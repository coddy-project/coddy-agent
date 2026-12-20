Feature: coddy serve --dry-run checks the addresses it would bind
  A daemon that fails to bind its port dies in a log file nobody is tailing yet.
  coddy serve --dry-run resolves the subsystems the configuration enables exactly as
  a start would, flags included, and tries each listen address once, so a taken port
  is reported in the terminal that typed the command, next to the line that set it.

  Scenario: the HTTP listen address is checked before the daemon starts
    Given a config.yaml with the HTTP API on a free port and a provider that answers
    When I run coddy serve with --dry-run --test-config
    Then the command succeeds
    And the report marks httpserver as ok mentioning "free"

  Scenario: a hidden launch can be checked without starting the dispatcher
    Given a config.yaml with the HTTP API on a free port and a provider that answers
    When I run coddy serve with --hide-terminal --dry-run --test-config
    Then the command succeeds
    And the report marks httpserver as ok mentioning "free"
    And no dispatcher is recorded

  Scenario: a port another process holds is reported at httpserver.port
    Given a config.yaml with the HTTP API on a port another process holds
    When I run coddy serve with --dry-run
    Then the command fails
    And the report marks httpserver as an error mentioning "in use"
    And the report points at the line of "port:"

  @metrics
  Scenario: the metrics listen address is checked before the daemon starts
    Given a config.yaml with the HTTP API and the metrics exporter on free ports
    When I run coddy serve with --dry-run --test-config
    Then the command succeeds
    And the report marks metrics as ok mentioning "free"

  @metrics
  Scenario: a port another process holds is reported at metrics.port
    Given a config.yaml with the metrics exporter on a port another process holds
    When I run coddy serve with --dry-run
    Then the command fails
    And the report marks metrics as an error mentioning "in use"
    And the report points at the line of "port:"
