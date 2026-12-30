Feature: The embedding host controls provider dispatch
  Scenario: Withdrawal during an admitted stream stops the next send
    Given a host has approved the provider
    When the host withdraws consent on the first text delta
    Then the admitted answer finishes
    And the same client cannot send a follow-up
