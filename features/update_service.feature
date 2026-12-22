Feature: Update service
  Scenario: A signed release is discovered, installed, and rolled back
    Given the update service has a signed newer release and a temporary executable
    When the update service checks for the latest release
    Then another update service can read the same release from its daily cache
    When the update service installs the confirmed release
    Then the executable is from the release and the previous executable is kept
    When the update service restores the previous executable
    Then the previous executable is back in place
