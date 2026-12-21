Feature: Scheduler reports in messenger extensions
  Scenario: Two destinations in one conversation receive the same report
    Given a messenger with two targets and a five-unit message limit
    When the scheduler publishes the same report with a file twice to both targets
    Then each target receives two text pieces and one file with its own keys
