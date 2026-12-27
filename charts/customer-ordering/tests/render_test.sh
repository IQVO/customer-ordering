#!/usr/bin/env bash
# Chart render assertions for customer-ordering: Postgres, Kafka and
# delivery-promise are the only runtime, so the mandatory configuration has no
# silent default, no *_MODE is ever rendered, the consumer group ids are stable
# chart values, the pod is hardened and has room to shut down, and the env
# cmd/api reads is the env the chart renders.
# Run: bash charts/customer-ordering/tests/render_test.sh   (needs helm)
set -euo pipefail

chart_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo_dir="$(cd "$chart_dir/../.." && pwd)"
release=customer-ordering
# Dummy values, no password: the chart refuses to render without a database
# source, Kafka brokers, the delivery-promise URL and the three consumer groups.
# None is ever dialled.
groups=(deliveryPromiseConsumerGroup:customer-ordering-delivery-promise
  orderSourcingConsumerGroup:customer-ordering-order-sourcing
  shippingConsumerGroup:customer-ordering-shipping lastMileConsumerGroup:customer-ordering-last-mile)
base=(--set database.url=postgres://u@example.invalid:5432/db
  --set kafka.brokers=kafka.example.invalid:9092
  --set config.deliveryPromiseUrl=http://delivery-promise.example.invalid)
for g in "${groups[@]}"; do base+=(--set "config.${g%%:*}=${g#*:}"); done
# Every optional value set, so every env var cmd/api can read is rendered.
everything=(--set config.deliveryPromiseTimeout=3s --set config.deliveryPromiseBudget=9s --set config.deliveryPromiseRetries=0 --set config.outboxRelayInterval=2s
  --set config.compensationRetryInterval=9s
  --set config.shutdownDrainDelay=5s --set consolidation.existingSecret=consolidation-key --set database.migrationsUrl=postgres://u@example.invalid:5432/direct
  --set autoscaling.api.enabled=true --set ingress.enabled=true --set gatewayApi.enabled=true)

fail() { echo "FAIL: $*" >&2; exit 1; }
command -v helm >/dev/null || fail "helm is not installed"

configmap="$(helm template "$release" "$chart_dir" "${base[@]}" --show-only templates/configmap.yaml)"
api_deployment="$(helm template "$release" "$chart_dir" "${base[@]}" --show-only templates/deployment.yaml)"
configmap_name="$(awk '/^  name:/ {print $2; exit}' <<<"$configmap")"
[[ -n "$configmap_name" ]] || fail "could not read the ConfigMap name"

# Every non-secret config value is rendered into the chart ConfigMap, and the api
# Deployment -- the only workload -- must mount it with envFrom, or a value that
# is only in the ConfigMap silently does nothing.
grep -A3 'envFrom:' <<<"$api_deployment" | grep -q 'configMapRef:' \
  || fail "api Deployment does not mount the ConfigMap via envFrom"
grep -A3 'envFrom:' <<<"$api_deployment" | grep -q "name: $configmap_name" \
  || fail "api Deployment envFrom does not reference ConfigMap $configmap_name"
grep -q 'checksum/config:' <<<"$api_deployment" || fail "the pods must roll when the ConfigMap changes (checksum/config)"

# A tuned config.* value reaches the ConfigMap the api mounts and the container env.
tuned="$(helm template "$release" "$chart_dir" "${base[@]}" --set config.outboxRelayInterval=7s --set config.outboxMaxAttempts=5 \
  --set config.compensationRetryInterval=11s --set config.compensationMaxAttempts=6 \
  --set config.deliveryPromiseTimeout=2s --set config.deliveryPromiseBudget=8s --set config.deliveryPromiseRetries=0 --show-only templates/configmap.yaml)"
grep -q 'OUTBOX_RELAY_INTERVAL: "7s"' <<<"$tuned" || fail "config.outboxRelayInterval is not rendered into the ConfigMap"
grep -q 'OUTBOX_MAX_ATTEMPTS: "5"' <<<"$tuned" || fail "config.outboxMaxAttempts is not rendered into the ConfigMap"
grep -q 'COMPENSATION_RETRY_INTERVAL: "11s"' <<<"$tuned" || fail "config.compensationRetryInterval is not rendered into the ConfigMap"
grep -q 'COMPENSATION_MAX_ATTEMPTS: "6"' <<<"$tuned" || fail "config.compensationMaxAttempts is not rendered into the ConfigMap"
grep -q 'DELIVERY_PROMISE_TIMEOUT: "2s"' <<<"$tuned" || fail "config.deliveryPromiseTimeout is not rendered into the ConfigMap"
grep -q 'DELIVERY_PROMISE_BUDGET: "8s"' <<<"$tuned" || fail "config.deliveryPromiseBudget is not rendered into the ConfigMap"
grep -q 'DELIVERY_PROMISE_RETRIES: "0"' <<<"$tuned" || fail "config.deliveryPromiseRetries (0 = no retry) is not rendered into the ConfigMap"

# The relay attempt cap defaults to 20 and 0 (unlimited) is rendered as is.
grep -q 'OUTBOX_MAX_ATTEMPTS: "20"' <<<"$configmap" || fail "OUTBOX_MAX_ATTEMPTS must default to 20"
grep -A1 'name: OUTBOX_MAX_ATTEMPTS' <<<"$api_deployment" | grep -q 'value: "20"' \
  || fail "api Deployment does not set OUTBOX_MAX_ATTEMPTS"
# The compensation worker's attempt cap defaults to 20 and renders in both places;
# an unset COMPENSATION_RETRY_INTERVAL renders nothing (binary default 5s).
grep -q 'COMPENSATION_MAX_ATTEMPTS: "20"' <<<"$configmap" || fail "COMPENSATION_MAX_ATTEMPTS must default to 20"
grep -A1 'name: COMPENSATION_MAX_ATTEMPTS' <<<"$api_deployment" | grep -q 'value: "20"' \
  || fail "api Deployment does not set COMPENSATION_MAX_ATTEMPTS"
if grep -q 'COMPENSATION_RETRY_INTERVAL' <<<"$configmap"; then
  fail "COMPENSATION_RETRY_INTERVAL must not render when config.compensationRetryInterval is empty"
fi
unlimited="$(helm template "$release" "$chart_dir" "${base[@]}" --set config.outboxMaxAttempts=0 --set config.compensationMaxAttempts=0 --show-only templates/configmap.yaml)"
grep -q 'OUTBOX_MAX_ATTEMPTS: "0"' <<<"$unlimited" || fail "config.outboxMaxAttempts=0 is not rendered"
grep -q 'COMPENSATION_MAX_ATTEMPTS: "0"' <<<"$unlimited" || fail "config.compensationMaxAttempts=0 is not rendered"
zero_drain="$(helm template "$release" "$chart_dir" "${base[@]}" --set config.shutdownDrainDelay=0 --show-only templates/configmap.yaml)"
grep -q 'SHUTDOWN_DRAIN_DELAY: "0"' <<<"$zero_drain" || fail "config.shutdownDrainDelay=0 is not rendered"

# Chart vs binary: every env var cmd/api reads must be rendered into the
# Deployment when every optional value is set. The names come from the binary's
# own os.Getenv / getenv("...") / env("...") literals and from the consumer
# spec table's *_CONSUMER_GROUP literals (read through a variable), so a new
# variable in cmd/api fails this test until the chart renders it.
binary_env() {
  {
    grep -ohE '(Getenv|getenv|env)\("[A-Z][A-Z0-9_]*"' "$repo_dir"/cmd/api/*.go --exclude='*_test.go' | sed -E 's/.*\("//; s/"$//'
    grep -ohE '"[A-Z][A-Z0-9_]*_CONSUMER_GROUP"' "$repo_dir"/cmd/api/*.go --exclude='*_test.go' | tr -d '"'
  } | sort -u
}
# Word splitting is safe: the names are [A-Z0-9_] only (bash 3.2 has no mapfile).
# shellcheck disable=SC2207
api_vars=($(binary_env))
(( ${#api_vars[@]} >= 13 )) || fail "found only ${#api_vars[@]} env names in cmd/api; the scan is looking in the wrong place"
full_deployment="$(helm template "$release" "$chart_dir" "${base[@]}" "${everything[@]}" --show-only templates/deployment.yaml)"
for var in "${api_vars[@]}" DATABASE_URL MIGRATIONS_DATABASE_URL KAFKA_BROKERS DELIVERY_PROMISE_URL DELIVERY_PROMISE_TIMEOUT DELIVERY_PROMISE_BUDGET DELIVERY_PROMISE_RETRIES \
  DELIVERY_PROMISE_CONSUMER_GROUP ORDER_SOURCING_CONSUMER_GROUP SHIPPING_CONSUMER_GROUP LAST_MILE_CONSUMER_GROUP DELIVERY_CHANGE_POLICY HTTP_ADDR OUTBOX_RELAY_INTERVAL \
  OUTBOX_MAX_ATTEMPTS SHUTDOWN_DRAIN_DELAY LOG_LEVEL; do
  grep -q "name: $var\$" <<<"$full_deployment" || fail "the api Deployment does not render $var, which cmd/api reads"
done

# Every key the ConfigMap renders is a variable cmd/api reads (no dead keys), and
# the ConfigMap never carries a DSN.
full_configmap="$(helm template "$release" "$chart_dir" "${base[@]}" "${everything[@]}" --show-only templates/configmap.yaml)"
api_known=" ${api_vars[*]} "
while read -r key; do
  [[ "$api_known" == *" $key "* ]] || fail "ConfigMap key $key is read by no binary"
done < <(awk '/^data:/ {d=1; next} d && /^  [A-Z]/ {sub(/:.*/, ""); sub(/^  /, ""); print}' <<<"$full_configmap")
if grep -qE '^  (MIGRATIONS_)?DATABASE_URL:' <<<"$full_configmap"; then fail "a DSN must never land in the ConfigMap"; fi

# The mandatory configuration is rendered from values.
env_value() { # env_value <rendered> <NAME>
  grep -A1 "name: $2\$" <<<"$1" | grep -m1 'value:' | sed -E 's/.*value: "?//; s/"$//'
}
[[ "$(env_value "$api_deployment" KAFKA_BROKERS)" == "kafka.example.invalid:9092" ]] || fail "KAFKA_BROKERS is not rendered from kafka.brokers"
[[ "$(env_value "$api_deployment" DELIVERY_PROMISE_URL)" == "http://delivery-promise.example.invalid" ]] \
  || fail "DELIVERY_PROMISE_URL is not rendered from config.deliveryPromiseUrl"
grep -q '^  KAFKA_BROKERS: "kafka.example.invalid:9092"' <<<"$configmap" || fail "the ConfigMap does not carry KAFKA_BROKERS"
grep -q '^  DELIVERY_PROMISE_URL: "http://delivery-promise.example.invalid"' <<<"$configmap" || fail "the ConfigMap does not carry DELIVERY_PROMISE_URL"
for kv in 'DELIVERY_PROMISE_CONSUMER_GROUP=customer-ordering-delivery-promise' 'ORDER_SOURCING_CONSUMER_GROUP=customer-ordering-order-sourcing' \
  'SHIPPING_CONSUMER_GROUP=customer-ordering-shipping' 'LAST_MILE_CONSUMER_GROUP=customer-ordering-last-mile'; do
  [[ "$(env_value "$api_deployment" "${kv%%=*}")" == "${kv#*=}" ]] || fail "the api Deployment does not render $kv"
  grep -q "^  ${kv%%=*}: \"${kv#*=}\"" <<<"$configmap" || fail "the ConfigMap does not carry $kv"
done
# The group ids are stable: they do not change with the release name and are
# never derived from the pod name or the release.
other="$(helm template another-release "$chart_dir" "${base[@]}" --show-only templates/deployment.yaml)"
for kv in 'DELIVERY_PROMISE_CONSUMER_GROUP=customer-ordering-delivery-promise' 'ORDER_SOURCING_CONSUMER_GROUP=customer-ordering-order-sourcing' \
  'SHIPPING_CONSUMER_GROUP=customer-ordering-shipping' 'LAST_MILE_CONSUMER_GROUP=customer-ordering-last-mile'; do
  [[ "$(env_value "$other" "${kv%%=*}")" == "${kv#*=}" ]] || fail "${kv%%=*} must not depend on the release name"
done
if grep -E 'name: [A-Z_]*CONSUMER_GROUP$' -A3 <<<"$api_deployment" | grep -qE 'fieldRef|metadata.name|HOSTNAME'; then
  fail "a consumer group id must never come from the pod name"
fi

# DATABASE_URL comes from a Secret; MIGRATIONS_DATABASE_URL is optional.
grep -A4 'name: DATABASE_URL$' <<<"$api_deployment" | grep -q 'secretKeyRef:' || fail "DATABASE_URL must come from a Secret (secretKeyRef)"
grep -A6 'name: MIGRATIONS_DATABASE_URL$' <<<"$api_deployment" | grep -q 'secretKeyRef:' || fail "MIGRATIONS_DATABASE_URL must come from a Secret (secretKeyRef)"
grep -A6 'name: MIGRATIONS_DATABASE_URL$' <<<"$api_deployment" | grep -q 'optional: true' || fail "MIGRATIONS_DATABASE_URL must be optional: true"
grep -A6 'name: MIGRATIONS_DATABASE_URL$' <<<"$api_deployment" | grep -q 'key: MIGRATIONS_DATABASE_URL' \
  || fail "MIGRATIONS_DATABASE_URL must read database.migrationsExistingSecretKey"
existing="$(helm template "$release" "$chart_dir" --set database.existingSecret=my-db --set kafka.brokers=k:9092 \
  --set config.deliveryPromiseUrl=http://dp "${base[@]:6}" --show-only templates/deployment.yaml)"
grep -A4 'name: DATABASE_URL$' <<<"$existing" | grep -q 'name: my-db' || fail "database.existingSecret must be the DATABASE_URL Secret"
no_secret="$(helm template "$release" "$chart_dir" --set database.existingSecret=my-db --set kafka.brokers=k:9092 \
  --set config.deliveryPromiseUrl=http://dp "${base[@]:6}")"
if grep -q 'kind: Secret' <<<"$no_secret"; then fail "no Secret may be created when database.existingSecret is set"; fi
helm template "$release" "$chart_dir" "${base[@]}" "${everything[@]}" | grep -q 'kind: Secret' || fail "database.url must create the Secret"

# CONSOLIDATION_KEY_SECRET (ADR 0012) comes from a Secret only and is optional:
# nothing renders without consolidation.existingSecret, the secretKeyRef is
# `optional: true` and reads consolidation.existingSecretKey, and the ConfigMap
# never carries it.
if grep -q 'CONSOLIDATION_KEY_SECRET' <<<"$api_deployment$configmap"; then
  fail "CONSOLIDATION_KEY_SECRET must not render without consolidation.existingSecret"
fi
grep -A7 'name: CONSOLIDATION_KEY_SECRET$' <<<"$full_deployment" | grep -q 'secretKeyRef:' || fail "CONSOLIDATION_KEY_SECRET must come from a Secret (secretKeyRef)"
grep -A7 'name: CONSOLIDATION_KEY_SECRET$' <<<"$full_deployment" | grep -q 'name: "consolidation-key"' || fail "CONSOLIDATION_KEY_SECRET must read consolidation.existingSecret"
grep -A7 'name: CONSOLIDATION_KEY_SECRET$' <<<"$full_deployment" | grep -q 'key: "CONSOLIDATION_KEY_SECRET"' || fail "CONSOLIDATION_KEY_SECRET must read consolidation.existingSecretKey"
grep -A7 'name: CONSOLIDATION_KEY_SECRET$' <<<"$full_deployment" | grep -q 'optional: true' || fail "CONSOLIDATION_KEY_SECRET must be optional: true"
if grep -q 'CONSOLIDATION_KEY_SECRET' <<<"$full_configmap"; then fail "the secret must never land in the ConfigMap"; fi
expect_extra_env_refusal() { # extraEnv may not bring the secret back as a plain value
  if helm template "$release" "$chart_dir" "${base[@]}" --set 'extraEnv[0].name=CONSOLIDATION_KEY_SECRET' --set 'extraEnv[0].value=x' >/dev/null 2>&1; then
    fail "extraEnv must not be able to set CONSOLIDATION_KEY_SECRET"
  fi
}
expect_extra_env_refusal

# Pod hardening, probes, the image tag and shutdown room.
for want in 'runAsNonRoot: true' 'readOnlyRootFilesystem: true' 'allowPrivilegeEscalation: false' 'type: RuntimeDefault' 'path: /healthz' 'path: /readyz'; do
  grep -q -- "$want" <<<"$api_deployment" || fail "the api Deployment lacks '$want'"
done
grep -A2 'drop:' <<<"$api_deployment" | grep -q 'ALL' || fail "the api container must drop ALL capabilities"
grep -B1 -A3 'livenessProbe:' <<<"$api_deployment" | grep -q 'livenessProbe' && grep -A3 'livenessProbe:' <<<"$api_deployment" | grep -q '/healthz' \
  || fail "livenessProbe must be /healthz"
grep -A3 'readinessProbe:' <<<"$api_deployment" | grep -q '/readyz' || fail "readinessProbe must be /readyz"
grep -q 'image: "ghcr.io/iqvo/customer-ordering:v0.1.0"' <<<"$api_deployment" \
  || fail "an empty image.tag must resolve to v<appVersion>, the tag the release job publishes"
grace="$(awk '/terminationGracePeriodSeconds:/ {print $2; exit}' <<<"$api_deployment")"
# SHUTDOWN_DRAIN_DELAY 5s + HTTP 10s + 3 consumers x 10s + relay 10s = 55s.
(( grace > 65 )) || fail "terminationGracePeriodSeconds is $grace; it must exceed the binary's shutdown bounds (65s)"

# No *_MODE, EVENT_PUBLISHER or in-memory/permissive wording anywhere in the render.
render_all="$(helm template "$release" "$chart_dir" "${base[@]}" "${everything[@]}")"
if grep -qE '(^|[^A-Z_])[A-Z]+_MODE\b' <<<"$render_all"; then fail "the render carries a *_MODE variable, which this service does not have"; fi
if grep -qiE 'in-memory|silently runs|permissive' <<<"$render_all"$'\n'"$(cat "$chart_dir/templates/NOTES.txt")"; then
  fail "the render or NOTES.txt mentions an in-memory / permissive mode"
fi

# Only the api component exists by default: one Deployment, one Service, no MCP, A2A, frontend, projector or reports.
for stray in mcp a2a frontend projector reports analytics; do
  if grep -qE "app.kubernetes.io/component: .*$stray" <<<"$render_all"; then fail "the chart must not render a $stray component"; fi
done
[[ "$(grep -c '^kind: Deployment' <<<"$render_all")" == 1 ]] || fail "exactly one Deployment (the api) must render"
[[ "$(grep -c '^kind: Service$' <<<"$render_all")" == 1 ]] || fail "exactly one Service (the api) must render"
for off in HorizontalPodAutoscaler Ingress HTTPRoute; do
  if grep -q "^kind: $off" <<<"$(helm template "$release" "$chart_dir" "${base[@]}")"; then fail "$off must be off by default"; fi
  grep -q "^kind: $off" <<<"$render_all" || fail "$off must render when enabled"
done

# --- observability (ADR 0007, fleet standard item 7) -----------------------------
# The api renders the fleet pipeline's env: the Collector endpoint, the service
# name, the version (image tag, appVersion when empty) and the environment.
otel_endpoint="otel-collector.observability.svc.cluster.local:4317"
[[ "$(env_value "$api_deployment" OTEL_EXPORTER_OTLP_ENDPOINT)" == "$otel_endpoint" ]] \
  || fail "the api Deployment does not render OTEL_EXPORTER_OTLP_ENDPOINT from otel.endpoint"
[[ "$(env_value "$api_deployment" OTEL_SERVICE_NAME)" == "customer-ordering" ]] \
  || fail "the api Deployment does not render OTEL_SERVICE_NAME=customer-ordering from otel.serviceName"
[[ "$(env_value "$api_deployment" SERVICE_VERSION)" == "0.1.0" ]] \
  || fail "SERVICE_VERSION must default to the chart appVersion"
[[ "$(env_value "$api_deployment" ENVIRONMENT)" == "production" ]] || fail "ENVIRONMENT must come from environment"
tagged="$(helm template "$release" "$chart_dir" "${base[@]}" --set image.tag=v9.9.9 --set otel.serviceName=orders --set otel.endpoint=http://collector:4317 \
  --set environment=staging --show-only templates/deployment.yaml)"
[[ "$(env_value "$tagged" SERVICE_VERSION)" == "v9.9.9" ]] || fail "SERVICE_VERSION must follow image.tag"
[[ "$(env_value "$tagged" OTEL_SERVICE_NAME)" == "orders" ]] || fail "OTEL_SERVICE_NAME must follow otel.serviceName"
[[ "$(env_value "$tagged" OTEL_EXPORTER_OTLP_ENDPOINT)" == "http://collector:4317" ]] || fail "OTEL_EXPORTER_OTLP_ENDPOINT must follow otel.endpoint"
[[ "$(env_value "$tagged" ENVIRONMENT)" == "staging" ]] || fail "ENVIRONMENT must follow environment"
# otel.enabled=false renders no OTEL_* env (SERVICE_VERSION stays: it also labels the logs' build).
otel_off="$(helm template "$release" "$chart_dir" "${base[@]}" --set otel.enabled=false --set mcp.enabled=true --set a2a.enabled=true \
  --set analytics.enabled=true --set analytics.database.projectorUrl=postgres://projector@example.invalid:5432/analytics)"
if grep -q 'name: OTEL_' <<<"$otel_off"; then fail "otel.enabled=false must render no OTEL_* env in any component"; fi
grep -q 'name: SERVICE_VERSION$' <<<"$otel_off" || fail "SERVICE_VERSION must still render with otel.enabled=false"
# The values are chart-owned: extraEnv may not set them a second time.
for owned in OTEL_SERVICE_NAME OTEL_EXPORTER_OTLP_ENDPOINT SERVICE_VERSION ENVIRONMENT; do
  err="$(helm template "$release" "$chart_dir" "${base[@]}" --set "extraEnv[0].name=$owned" --set 'extraEnv[0].value=x' 2>&1)" \
    && fail "extraEnv must not be able to set $owned"
  grep -qF "extraEnv sets $owned" <<<"$err" || fail "the refusal for extraEnv $owned does not name it: $err"
done

# --- refusals: the mandatory values name themselves ---------------------------------
expect_refusal() { # expect_refusal <why> <needle> <helm args...>
  local why="$1" needle="$2" err; shift 2
  if err="$(helm template "$release" "$chart_dir" "$@" 2>&1)"; then
    fail "the chart must refuse to render: $why"
  fi
  grep -qF -- "$needle" <<<"$err" || fail "the refusal for '$why' does not name '$needle':
$err"
}
# args that satisfy everything except the one value a case removes.
mandatory_except() { # mandatory_except <database|kafka|deliveryPromiseUrl|<group key>>
  local skip="$1" out=()
  [[ "$skip" == database ]] || out+=(--set database.url=postgres://u@h/db)
  [[ "$skip" == kafka ]] || out+=(--set kafka.brokers=k:9092)
  [[ "$skip" == deliveryPromiseUrl ]] || out+=(--set config.deliveryPromiseUrl=http://dp)
  for g in "${groups[@]}"; do
    [[ "${g%%:*}" == "$skip" ]] || out+=(--set "config.${g%%:*}=${g#*:}")
  done
  printf '%s\n' "${out[@]}"
}
refusal_without() { # refusal_without <value to leave out> <needle>
  local args=()
  while IFS= read -r line; do args+=("$line"); done < <(mandatory_except "$1")
  expect_refusal "no $1" "$2" "${args[@]}"
}
refusal_without database "database.url or database.existingSecret"
refusal_without kafka "kafka.brokers"
refusal_without deliveryPromiseUrl "config.deliveryPromiseUrl"
for g in "${groups[@]}"; do refusal_without "${g%%:*}" "config.${g%%:*}"; done
expect_refusal "a *_MODE through extraEnv" "_MODE" "${base[@]}" --set 'extraEnv[0].name=SHIPPING_MODE' --set 'extraEnv[0].value=permissive'
expect_refusal "a *_MODE through extraEnv (off)" "_MODE" "${base[@]}" --set 'extraEnv[0].name=DEMAND_MODE' --set 'extraEnv[0].value=off'
expect_refusal "a consumer group through extraEnv" "SHIPPING_CONSUMER_GROUP" "${base[@]}" --set 'extraEnv[0].name=SHIPPING_CONSUMER_GROUP' --set 'extraEnv[0].value=x'
expect_refusal "a chart-owned variable through extraEnv" "DATABASE_URL" "${base[@]}" --set 'extraEnv[0].name=DATABASE_URL' --set 'extraEnv[0].value=x'
expect_refusal "a grace period under the shutdown bounds" "terminationGracePeriodSeconds" "${base[@]}" --set terminationGracePeriodSeconds=45
expect_refusal "a grace period equal to the shutdown bounds" "must exceed 65" "${base[@]}" --set terminationGracePeriodSeconds=65
expect_refusal "no grace period" "terminationGracePeriodSeconds" "${base[@]}" --set terminationGracePeriodSeconds=0
helm template "$release" "$chart_dir" "${base[@]}" --set terminationGracePeriodSeconds=66 >/dev/null \
  || fail "a 66s grace period (just above the 65s bounds) must still render"
# A longer drain delay raises the bar by the same amount.
expect_refusal "a 30s drain delay with the default grace period" "must exceed 90" "${base[@]}" --set config.shutdownDrainDelay=30s
helm template "$release" "$chart_dir" "${base[@]}" --set config.shutdownDrainDelay=30s --set terminationGracePeriodSeconds=91 >/dev/null \
  || fail "a 30s drain delay with a 91s grace period must render"
expect_refusal "a drain delay the chart cannot size" "config.shutdownDrainDelay" "${base[@]}" --set config.shutdownDrainDelay=soon
expect_refusal "an http address off the container port" "config.httpAddr" "${base[@]}" --set config.httpAddr=:9090

# --- optional components (ADR 0005 mcp, ADR 0008 a2a, ADR 0006 web remote) -----
# All are OFF by default: the default render stays exactly one Deployment and
# one Service (asserted above). Here they render alone and together.

# binary_env_of <main.go...>: the env literals one binary reads.
binary_env_of() {
  local f
  for f in "$@"; do
    grep -hoE '(Getenv|getenv|env)\("[A-Z][A-Z0-9_]*"' "$f" || true
  done | sed -E 's/.*"([A-Z0-9_]+)".*/\1/' | sort -u
}
# assert_env_rendered <rendered> <label> <vars...>
assert_env_rendered() {
  local rendered="$1" label="$2"; shift 2
  local var
  for var in "$@"; do
    grep -q "name: $var\$" <<<"$rendered" || fail "$label does not render $var, which its binary reads"
  done
}

# mcp: its own env, never the api ConfigMap, never Kafka (ADR 0005).
mcp_dep="$(helm template "$release" "$chart_dir" "${base[@]}" --set mcp.enabled=true --show-only templates/mcp-deployment.yaml)"
grep -q 'app.kubernetes.io/component: mcp' <<<"$mcp_dep" || fail "the mcp Deployment was not rendered with mcp.enabled=true"
grep -q 'command: \["/app/mcp"\]' <<<"$mcp_dep" || fail "the mcp Deployment must run /app/mcp"
if grep -q 'configMapRef:' <<<"$mcp_dep"; then fail "mcp-deployment.yaml must not mount the api ConfigMap"; fi
if grep -Eq 'name: (KAFKA_BROKERS|DELIVERY_PROMISE_[A-Z_]+|ORDER_SOURCING_[A-Z_]+|SHIPPING_[A-Z_]+|LAST_MILE_[A-Z_]+|OUTBOX_[A-Z_]+|[A-Z]+_CONSUMER_GROUP)$' <<<"$mcp_dep"; then
  fail "the mcp Deployment must not get Kafka/relay/consumer/delivery-promise env (read-only, never dials Kafka)"
fi
# shellcheck disable=SC2207
mcp_vars=($(binary_env_of "$repo_dir"/cmd/mcp/main.go "$repo_dir"/cmd/mcp/telemetry.go))
(( ${#mcp_vars[@]} >= 5 )) || fail "found only ${#mcp_vars[@]} env literals in cmd/mcp/main.go; the scan is looking in the wrong place"
assert_env_rendered "$mcp_dep" "the mcp Deployment" "${mcp_vars[@]}" DATABASE_URL MIGRATIONS_DATABASE_URL MCP_ADDR LOG_LEVEL SERVICE_VERSION ENVIRONMENT \
  OTEL_SERVICE_NAME OTEL_EXPORTER_OTLP_ENDPOINT
mcp_versioned="$(helm template "$release" "$chart_dir" "${base[@]}" --set mcp.enabled=true --set mcp.serviceVersion=dev --show-only templates/mcp-deployment.yaml)"
[[ "$(env_value "$mcp_versioned" SERVICE_VERSION)" == "dev" ]] || fail "SERVICE_VERSION must come from mcp.serviceVersion"
[[ "$(env_value "$mcp_dep" SERVICE_VERSION)" == "0.1.0" ]] || fail "the mcp SERVICE_VERSION must default to the image tag / appVersion, like the api"
[[ "$(env_value "$mcp_dep" OTEL_SERVICE_NAME)" == "customer-ordering-mcp" ]] || fail "the mcp component must export as <otel.serviceName>-mcp"
[[ "$(env_value "$mcp_dep" OTEL_EXPORTER_OTLP_ENDPOINT)" == "$otel_endpoint" ]] || fail "the mcp component must export to otel.endpoint"
mcp_named="$(helm template "$release" "$chart_dir" "${base[@]}" --set mcp.enabled=true --set otel.serviceName=orders --show-only templates/mcp-deployment.yaml)"
[[ "$(env_value "$mcp_named" OTEL_SERVICE_NAME)" == "orders-mcp" ]] || fail "the mcp service name must follow otel.serviceName"
[[ "$(env_value "$mcp_dep" ENVIRONMENT)" == "production" ]] || fail "ENVIRONMENT must come from mcp.environment"
mcp_svc="$(helm template "$release" "$chart_dir" "${base[@]}" --set mcp.enabled=true --show-only templates/mcp-service.yaml)"
grep -q 'kind: Service' <<<"$mcp_svc" || fail "the mcp Service was not rendered with mcp.enabled=true"
grep -q 'app.kubernetes.io/component: mcp' <<<"$mcp_svc" || fail "the mcp Service must select component=mcp"

# The mcp route is a SEPARATE switch: mcp on alone exposes nothing.
mcp_noroute="$(helm template "$release" "$chart_dir" "${base[@]}" --set mcp.enabled=true)"
if grep -q 'kind: HTTPRoute' <<<"$mcp_noroute"; then fail "the mcp HTTPRoute must not render while mcp.route.enabled is false"; fi
mcp_route="$(helm template "$release" "$chart_dir" "${base[@]}" --set mcp.enabled=true --set mcp.route.enabled=true --show-only templates/mcp-route.yaml)"
grep -q 'value: /api/mcp/customer-ordering' <<<"$mcp_route" || fail "the mcp route must carry its configured host path"
grep -q 'replacePrefixMatch: /mcp' <<<"$mcp_route" || fail "the mcp route must rewrite the prefix to /mcp (the SDK's canonical endpoint)"
grep -q "name: $release-mcp" <<<"$mcp_route" || fail "the mcp route must target the mcp Service"

# a2a: its own env, never the api ConfigMap, never Kafka or an event publisher
# (read-only, ADR 0008).
a2a_dep="$(helm template "$release" "$chart_dir" "${base[@]}" --set a2a.enabled=true --show-only templates/a2a-deployment.yaml)"
grep -q 'app.kubernetes.io/component: a2a' <<<"$a2a_dep" || fail "the a2a Deployment was not rendered with a2a.enabled=true"
grep -q 'command: \[\"/app/a2a\"\]' <<<"$a2a_dep" || fail "the a2a Deployment must run /app/a2a"
if grep -q 'configMapRef:' <<<"$a2a_dep"; then fail "a2a-deployment.yaml must not mount the api ConfigMap"; fi
if grep -Eq 'name: (KAFKA_BROKERS|EVENT_PUBLISHER|DELIVERY_PROMISE_[A-Z_]+|ORDER_SOURCING_[A-Z_]+|SHIPPING_[A-Z_]+|LAST_MILE_[A-Z_]+|OUTBOX_[A-Z_]+|[A-Z]+_CONSUMER_GROUP)$' <<<"$a2a_dep"; then
  fail "the a2a Deployment must not get Kafka/EVENT_PUBLISHER/relay/consumer/delivery-promise env (read-only, never dials Kafka)"
fi
# Mandatory variables: every "<VAR> is required" boot error of cmd/a2a (the regex
# must allow digits, or A2A_AGENT_URL is read as A_AGENT_URL) and every env
# literal the binary reads must be rendered.
# shellcheck disable=SC2207
a2a_required=($(grep -ohE '[A-Z][A-Z0-9_]+ is required' "$repo_dir"/cmd/a2a/*.go --exclude='*_test.go' | sed -E 's/ is required//' | sort -u || true))
(( ${#a2a_required[@]} >= 2 )) || fail "found only ${#a2a_required[@]} mandatory variables in cmd/a2a; the scan is looking in the wrong place"
[[ " ${a2a_required[*]} " == *" A2A_AGENT_URL "* ]] || fail "cmd/a2a no longer refuses to boot without A2A_AGENT_URL (scan found: ${a2a_required[*]})"
# shellcheck disable=SC2207
a2a_vars=($(binary_env_of "$repo_dir"/cmd/a2a/main.go "$repo_dir"/cmd/a2a/telemetry.go))
(( ${#a2a_vars[@]} >= 6 )) || fail "found only ${#a2a_vars[@]} env literals in cmd/a2a; the scan is looking in the wrong place"
assert_env_rendered "$a2a_dep" "the a2a Deployment" "${a2a_required[@]}" "${a2a_vars[@]}" A2A_ADDR A2A_AGENT_URL DATABASE_URL MIGRATIONS_DATABASE_URL \
  LOG_LEVEL SERVICE_VERSION ENVIRONMENT OTEL_SERVICE_NAME OTEL_EXPORTER_OTLP_ENDPOINT
[[ "$(env_value "$a2a_dep" A2A_ADDR)" == ":8093" ]] || fail "A2A_ADDR must default to :8093"
# A2A_AGENT_URL defaults to the in-cluster Service DNS of the release namespace
# and is overridable through a2a.agentUrl.
a2a_ns="$(helm template "$release" "$chart_dir" "${base[@]}" --namespace shop --set a2a.enabled=true --show-only templates/a2a-deployment.yaml)"
[[ "$(env_value "$a2a_ns" A2A_AGENT_URL)" == "http://$release-a2a.shop.svc.cluster.local:8093/" ]] \
  || fail "A2A_AGENT_URL must default to http://<fullname>-a2a.<namespace>.svc.cluster.local:8093/, got '$(env_value "$a2a_ns" A2A_AGENT_URL)'"
a2a_url="$(helm template "$release" "$chart_dir" "${base[@]}" --set a2a.enabled=true --set a2a.agentUrl=https://gw.example/api/a2a/customer-ordering/ --show-only templates/a2a-deployment.yaml)"
[[ "$(env_value "$a2a_url" A2A_AGENT_URL)" == "https://gw.example/api/a2a/customer-ordering/" ]] || fail "A2A_AGENT_URL must follow a2a.agentUrl"
a2a_versioned="$(helm template "$release" "$chart_dir" "${base[@]}" --set a2a.enabled=true --set a2a.serviceVersion=dev --show-only templates/a2a-deployment.yaml)"
[[ "$(env_value "$a2a_versioned" SERVICE_VERSION)" == "dev" ]] || fail "SERVICE_VERSION must come from a2a.serviceVersion"
[[ "$(env_value "$a2a_dep" SERVICE_VERSION)" == "0.1.0" ]] || fail "the a2a SERVICE_VERSION must default to the image tag / appVersion, like the api"
[[ "$(env_value "$a2a_dep" OTEL_SERVICE_NAME)" == "customer-ordering-a2a" ]] || fail "the a2a component must export as <otel.serviceName>-a2a"
[[ "$(env_value "$a2a_dep" OTEL_EXPORTER_OTLP_ENDPOINT)" == "$otel_endpoint" ]] || fail "the a2a component must export to otel.endpoint"
[[ "$(env_value "$a2a_dep" ENVIRONMENT)" == "production" ]] || fail "ENVIRONMENT must come from a2a.environment"
a2a_svc="$(helm template "$release" "$chart_dir" "${base[@]}" --set a2a.enabled=true --show-only templates/a2a-service.yaml)"
grep -q 'kind: Service' <<<"$a2a_svc" || fail "the a2a Service was not rendered with a2a.enabled=true"
grep -q 'app.kubernetes.io/component: a2a' <<<"$a2a_svc" || fail "the a2a Service must select component=a2a"
grep -q 'port: 8093' <<<"$a2a_svc" || fail "the a2a Service must listen on 8093"

# The a2a route is a SEPARATE switch: a2a on alone exposes nothing.
a2a_noroute="$(helm template "$release" "$chart_dir" "${base[@]}" --set a2a.enabled=true)"
if grep -q 'kind: HTTPRoute' <<<"$a2a_noroute"; then fail "the a2a HTTPRoute must not render while a2a.route.enabled is false"; fi
a2a_route="$(helm template "$release" "$chart_dir" "${base[@]}" --set a2a.enabled=true --set a2a.route.enabled=true --show-only templates/a2a-route.yaml)"
grep -q 'value: /api/a2a/customer-ordering' <<<"$a2a_route" || fail "the a2a route must carry its configured host path"
grep -qE 'replacePrefixMatch: /$' <<<"$a2a_route" || fail "the a2a route must rewrite the prefix to / (the JSON-RPC root; the agent card stays reachable)"
grep -q "name: $release-a2a" <<<"$a2a_route" || fail "the a2a route must target the a2a Service"
if grep -qiE 'plugin|auth' <<<"$(grep -v '^\s*#' <<<"$a2a_route" | sed -e '/{{-/,/-}}/d')"; then fail "the a2a route must carry no auth plugin"; fi

# The web remote: its own nginx Deployment + ClusterIP Service, no DB/Kafka
# env, and no route in this chart (the Nginx web gateway owns
# /mfes/customer-ordering/).
frontend_dep="$(helm template "$release" "$chart_dir" "${base[@]}" --set frontend.enabled=true --show-only templates/frontend-deployment.yaml)"
frontend_svc="$(helm template "$release" "$chart_dir" "${base[@]}" --set frontend.enabled=true --show-only templates/frontend-service.yaml)"
grep -q 'app.kubernetes.io/component: frontend' <<<"$frontend_dep" || fail "the frontend Deployment was not rendered with frontend.enabled=true"
grep -q 'type: ClusterIP' <<<"$frontend_svc" || fail "the frontend Service must stay ClusterIP"
if grep -Eq 'name: [A-Z_]+$' <<<"$frontend_dep"; then fail "the frontend Deployment must render no env at all (it serves static bytes)"; fi
if helm template "$release" "$chart_dir" "${base[@]}" --set frontend.enabled=true | grep -E 'kind: (Ingress|HTTPRoute)' | grep -q frontend; then
  fail "frontend routing must not live in this chart"
fi

# --- analytics read side (ADR 0018): co-projector + co-reports -----------------
# OFF by default (the default render names no analytics component, asserted
# above). On, it adds a projector Deployment (no Service) and a reports
# Deployment + Service, both unauthenticated like every surface of this service.
an=(--set analytics.enabled=true --set analytics.database.projectorUrl=postgres://projector@example.invalid:5432/analytics)
projector_dep="$(helm template "$release" "$chart_dir" "${base[@]}" "${an[@]}" --show-only templates/analytics-projector-deployment.yaml)"
reports_dep="$(helm template "$release" "$chart_dir" "${base[@]}" "${an[@]}" --show-only templates/analytics-reports-deployment.yaml)"
grep -q 'app.kubernetes.io/component: analytics-projector' <<<"$projector_dep" || fail "the projector Deployment was not rendered with analytics.enabled=true"
grep -q 'command: \["/app/co-projector"\]' <<<"$projector_dep" || fail "the projector Deployment must run /app/co-projector"
grep -q 'app.kubernetes.io/component: analytics-reports' <<<"$reports_dep" || fail "the reports Deployment was not rendered with analytics.enabled=true"
grep -q 'command: \["/app/co-reports"\]' <<<"$reports_dep" || fail "the reports Deployment must run /app/co-reports"
for dep in "$projector_dep" "$reports_dep"; do
  if grep -q 'configMapRef:' <<<"$dep"; then fail "the analytics Deployments must not mount the api ConfigMap"; fi
  if grep -Eq 'name: (DATABASE_URL|MIGRATIONS_DATABASE_URL|CONSOLIDATION_KEY_SECRET|DELIVERY_PROMISE_[A-Z_]+|OUTBOX_[A-Z_]+|(DELIVERY_PROMISE|ORDER_SOURCING|SHIPPING|LAST_MILE)_CONSUMER_GROUP)$' <<<"$dep"; then
    fail "the analytics Deployments must never get the OLTP DSN, the consolidation secret, delivery-promise, relay or OLTP consumer env"
  fi
done
# Every env literal cmd/co-projector reads is rendered, and every variable it requires.
# shellcheck disable=SC2207
projector_vars=($(binary_env_of "$repo_dir/cmd/co-projector/main.go" "$repo_dir/cmd/co-projector/telemetry.go"))
(( ${#projector_vars[@]} >= 8 )) || fail "found only ${#projector_vars[@]} env literals in cmd/co-projector; the scan is looking in the wrong place"
assert_env_rendered "$projector_dep" "the projector Deployment" "${projector_vars[@]}" OTEL_SERVICE_NAME OTEL_EXPORTER_OTLP_ENDPOINT SERVICE_VERSION ENVIRONMENT
# shellcheck disable=SC2207
projector_required=($(grep -ohE '"[A-Z][A-Z0-9_]+ is required' "$repo_dir"/cmd/co-projector/main.go | sed -E 's/^"//; s/ is required//' | sort -u || true))
(( ${#projector_required[@]} >= 2 )) || fail "found only ${#projector_required[@]} required variables in cmd/co-projector/main.go"
assert_env_rendered "$projector_dep" "the projector Deployment (required)" "${projector_required[@]}"
# cmd/co-reports: every literal but ANALYTICS_DATABASE_URL, its single-role local
# fallback, which the chart deliberately does NOT render (the reports pod gets the
# reader DSN only).
# shellcheck disable=SC2207
reports_vars=($(binary_env_of "$repo_dir/cmd/co-reports/main.go" "$repo_dir/cmd/co-reports/telemetry.go" | grep -vx 'ANALYTICS_DATABASE_URL'))
(( ${#reports_vars[@]} >= 6 )) || fail "found only ${#reports_vars[@]} env literals in cmd/co-reports; the scan is looking in the wrong place"
binary_env_of "$repo_dir/cmd/co-reports/main.go" | grep -qx 'ANALYTICS_DATABASE_URL' || fail "cmd/co-reports no longer reads the ANALYTICS_DATABASE_URL fallback; drop this exception"
assert_env_rendered "$reports_dep" "the reports Deployment" "${reports_vars[@]}" OTEL_SERVICE_NAME OTEL_EXPORTER_OTLP_ENDPOINT SERVICE_VERSION ENVIRONMENT
if grep -Eq 'name: (KAFKA_BROKERS|ANALYTICS_DATABASE_URL|ANALYTICS_CONSUMER_GROUP)$' <<<"$reports_dep"; then
  fail "the reports Deployment gets neither Kafka nor any DSN but the reader's"
fi
[[ "$(env_value "$projector_dep" ADMIN_ADDR)" == ":8091" ]] || fail "ADMIN_ADDR must default to :8091"
[[ "$(env_value "$projector_dep" ANALYTICS_CONSUMER_GROUP)" == "customer-ordering-analytics" ]] || fail "the projector group must default to customer-ordering-analytics"
[[ "$(env_value "$projector_dep" KAFKA_BROKERS)" == "kafka.example.invalid:9092" ]] || fail "the projector KAFKA_BROKERS must come from kafka.brokers"
[[ "$(env_value "$reports_dep" HTTP_ADDR)" == ":8092" ]] || fail "the reports HTTP_ADDR must default to :8092"
[[ "$(env_value "$projector_dep" OTEL_SERVICE_NAME)" == "customer-ordering-projector" ]] || fail "the projector must export as <otel.serviceName>-projector"
[[ "$(env_value "$reports_dep" OTEL_SERVICE_NAME)" == "customer-ordering-reports" ]] || fail "the reports must export as <otel.serviceName>-reports"
[[ "$(env_value "$reports_dep" SERVICE_VERSION)" == "0.1.0" ]] || fail "the analytics SERVICE_VERSION must default to the image tag / appVersion"
grep -A4 'name: ANALYTICS_DATABASE_URL$' <<<"$projector_dep" | grep -q 'secretKeyRef:' || fail "ANALYTICS_DATABASE_URL must come from a Secret"
grep -A4 'name: ANALYTICS_READER_DATABASE_URL$' <<<"$reports_dep" | grep -q 'secretKeyRef:' || fail "ANALYTICS_READER_DATABASE_URL must come from a Secret"
# The reports Service (component analytics-reports, :80 -> http); the projector has none.
[[ "$(grep -c '^kind: Service' <<<"$reports_dep")" == 1 ]] || fail "the reports Service was not rendered"
grep -q 'port: 80$' <<<"$reports_dep" || fail "the reports Service must listen on :80"
analytics_all="$(helm template "$release" "$chart_dir" "${base[@]}" "${an[@]}")"
if grep -B2 -A8 '^kind: Service' <<<"$analytics_all" | grep -q 'component: analytics-projector'; then fail "the projector must have no Service"; fi
# The analytics Secret: both keys, the reader falling back to the projector DSN; an
# existing Secret replaces it.
analytics_secret="$(helm template "$release" "$chart_dir" "${base[@]}" "${an[@]}" --show-only templates/analytics-secret.yaml)"
[[ "$(grep -c 'postgres://projector@example.invalid:5432/analytics' <<<"$analytics_secret")" == 2 ]] \
  || fail "the analytics Secret must carry ANALYTICS_DATABASE_URL and the ANALYTICS_READER_DATABASE_URL fallback"
reader_secret="$(helm template "$release" "$chart_dir" "${base[@]}" "${an[@]}" --set analytics.database.reportsUrl=postgres://reports@example.invalid/a --show-only templates/analytics-secret.yaml)"
grep -q 'ANALYTICS_READER_DATABASE_URL: "postgres://reports@example.invalid/a"' <<<"$reader_secret" || fail "analytics.database.reportsUrl must be the reader DSN"
existing_an="$(helm template "$release" "$chart_dir" "${base[@]}" --set analytics.enabled=true --set analytics.database.existingSecret=an-sec)"
grep -q 'name: an-sec' <<<"$existing_an" || fail "analytics.database.existingSecret is not referenced"
if grep -q "name: $release-analytics\$" <<<"$existing_an"; then fail "no analytics Secret may be created with analytics.database.existingSecret"; fi
# The Kong route is opt-in, rewrites to /reports and outranks the API route's
# prefix (it sits inside /api/customer-ordering: without regex-priority Kong
# answers /reports/* from the API Service with 404).
if grep -q 'kind: HTTPRoute' <<<"$analytics_all"; then fail "the reports HTTPRoute must not render while analytics.reports.route.enabled is false"; fi
reports_route="$(helm template "$release" "$chart_dir" "${base[@]}" "${an[@]}" --set analytics.reports.route.enabled=true --show-only templates/analytics-reports-route.yaml)"
grep -q 'replacePrefixMatch: /reports' <<<"$reports_route" || fail "the reports HTTPRoute must rewrite its prefix to /reports"
grep -q 'value: /api/customer-ordering/reports' <<<"$reports_route" || fail "the reports HTTPRoute must listen on /api/customer-ordering/reports"
grep -q 'konghq.com/regex-priority: "10"' <<<"$reports_route" || fail "the reports HTTPRoute must carry konghq.com/regex-priority: \"10\" (it sits inside the API route's prefix)"
grep -q "name: $release-reports\$" <<<"$reports_route" || fail "the reports HTTPRoute must target the reports Service"
if grep -qiE 'plugin|auth' <<<"$(grep -v '^\s*#' <<<"$reports_route" | sed -e '/{{-/,/-}}/d')"; then fail "the reports route must carry no auth plugin"; fi
an_off="$(helm template "$release" "$chart_dir" "${base[@]}" --set analytics.reports.route.enabled=true --set analytics.database.projectorUrl=postgres://p@h/a)"
if grep -q 'component: analytics' <<<"$an_off"; then fail "nothing of analytics may render while analytics.enabled is false"; fi
# Refusals: a DSN source, the brokers and a consumer group.
expect_refusal "analytics without a DSN" "analytics.database.projectorUrl" "${base[@]}" --set analytics.enabled=true
expect_refusal "analytics without a consumer group" "analytics.projector.consumerGroup" "${base[@]}" "${an[@]}" --set analytics.projector.consumerGroup=
expect_refusal "analytics without brokers" "kafka.brokers" "${base[@]}" "${an[@]}" --set kafka.brokers=

# ALL optional components render TOGETHER (ct lint's values file).
together="$(helm template "$release" "$chart_dir" -f "$chart_dir/ci/all-components-values.yaml")"
for component in api mcp a2a frontend analytics-projector analytics-reports; do
  grep -q "app.kubernetes.io/component: $component\$" <<<"$together" || fail "the full render lacks the $component component"
done
[[ "$(grep -c '^kind: Deployment' <<<"$together")" == 6 ]] || fail "the full render must carry the api, mcp, a2a, frontend, projector and reports Deployments"
[[ "$(grep -c '^kind: Service$' <<<"$together")" == 5 ]] || fail "the full render must carry the api, mcp, a2a, frontend and reports Services (the projector has none)"

echo "PASS: customer-ordering chart render assertions"
