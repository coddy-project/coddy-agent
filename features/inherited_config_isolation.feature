Feature: Test processes isolate inherited configuration
  Scenario: An inherited configuration does not affect a test process
    Given a parent configuration with a migration sentinel
    When a test process loads its configuration with the parent path inherited
    Then the test process uses its isolated configuration
    And the parent configuration remains unchanged without backup files
