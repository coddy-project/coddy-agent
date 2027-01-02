Feature: Target-side swarm JavaScript evaluation
  Scenario: An authenticated peer cannot evaluate when the target has not opted in
    Given a target with a configured HTTP bearer
    When the peer requests a swarm evaluation
    Then the target refuses the disabled evaluation

  Scenario: An authenticated peer receives the result of a script from an opted-in target
    Given a target that allows remote evaluations
    When the peer requests a swarm evaluation
    Then the target returns the JSON result 42
