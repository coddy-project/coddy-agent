Feature: The web UI recovers when its selected remote is offline
  Scenario: The phone can return to Local while remote extension discovery is stuck
    Given the web UI reloads on a remote that does not answer
    When the remote extension catalog never responds
    Then the environment selector and Switch to Local action become available
