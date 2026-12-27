Feature: A shopper moves a delivery to a later day or holds it
  ADR 0023. last-mile-delivery answers a request; there is no expiry and the policy is off by default.

  Background:
    Given a registered shopper
    And delivery-promise holds offer "offer-1" for group 1 and offer "offer-2" for group 2
    And the shopper has placed a cart of 3 lines in 2 groups
    And delivery-promise offers 3 later days for group 1

  Scenario: With the policy off nothing is offered and a request is refused
    Given order-sourcing locks group 1
    Then no delivery change is offered
    When the shopper moves group 1 to later day 1
    Then the delivery change is refused with "delivery changes are disabled"
    And no delivery change event was published

  Scenario: A later day accepted by last-mile-delivery is applied once
    Given delivery changes are allowed
    And order-sourcing locks group 1
    Then group 1 can be moved to 3 later days
    When the shopper moves group 1 to later day 1
    Then the delivery change of group 1 is "REQUESTED"
    When the shopper holds group 1 for 2 days
    Then the delivery change is refused with "delivery change pending"
    When last-mile-delivery accepts the hold twice
    Then the delivery change of group 1 is "APPLIED"
    And the delivery change events are "DeliveryChangeRequested,DeliveryChangeApplied"

  Scenario: A package already at the station is refused by last-mile-delivery
    Given delivery changes are allowed
    And order-sourcing locks group 1
    When the shopper holds group 1 for 2 days
    And last-mile-delivery refuses the hold with "ALREADY_AT_STATION"
    Then the delivery change of group 1 is "REFUSED"
    And the delivery change events are "DeliveryChangeRequested,DeliveryChangeRefused"

  Scenario: A group that is not locked is not eligible
    Given delivery changes are allowed
    When the shopper moves group 1 to later day 1
    Then the delivery change is refused with "delivery change not eligible"

  Scenario: A day delivery-promise does not offer is refused
    Given delivery changes are allowed
    And order-sourcing locks group 1
    When the shopper holds group 1 for 7 days
    Then the delivery change is refused with "delivery change day unavailable"

  Scenario: A revision the shopper asked for is not a delay
    Given the shopper notice policy tells about delays
    When delivery-promise revises the promise of group 1 because "CUSTOMER_REQUESTED"
    Then group 1 has revision 1 and delivers one day later
    And 0 delay notices were decided
    When delivery-promise revises the promise of group 2 because "NODE_EXCLUDED"
    Then 1 delay notices were decided
