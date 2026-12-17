-- ADR 0021: the time of the latest risk fact applied to a group's signal row
-- (PromiseAtRisk.detectedAt, or PromiseRiskCleared.clearedAt). A risk fact older
-- than it is stale and changes nothing. NULL = no risk fact yet (rows written
-- before this column, or a group never at risk).
ALTER TABLE group_signals ADD COLUMN at_risk_at timestamptz;
