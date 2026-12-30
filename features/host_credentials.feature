Feature: An embedded host owns provider keys and remote tokens
  Scenario: Set credentials in Settings and reopen the same installation
    Given an embedded editor with a private credential store
    When Settings saves a provider key and a remote token
    Then the configuration, recovery files and settings response contain no credential values
    And the reopened provider and remote can authenticate
