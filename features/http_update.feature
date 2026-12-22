Feature: Update a server through the HTTP API
  The Web UI reads the cached release state, refreshes it on demand, installs a
  confirmed release, and asks the server to restart. Update progress uses the
  same event stream as the rest of the interface, and a relay mount forwards
  the routes to its node unchanged.

  Scenario: Install and restart with progress events
    Given an HTTP update service with release "1.2.3"
    And a client subscribed to server events
    When the client reads the update status
    Then the update status describes release "1.2.3"
    When the client manually checks for updates
    Then the update request is accepted
    And the update service checked for a release
    When the client installs release "1.2.3"
    Then the update request is accepted
    And an update progress event reports phase "installed"
    When the client restarts into release "1.2.3"
    Then the update request is accepted
    And the update restart was requested

  Scenario: Update a node through a relay mount
    Given a relay with an updateable node running release "1.2.3"
    When the client installs release "1.2.3" through the relay
    Then the update request is accepted
    And an update progress event reports phase "installed" through the relay
    When the client restarts into release "1.2.3" through the relay
    Then the update request is accepted
    And the update restart was requested
