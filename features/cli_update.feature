Feature: Update Coddy from the console
  The console checks for a release without sending the command to the agent,
  confirms the installation, and can update and restart a server it is attached
  to through the same routes used by the web interface.

  Background:
    Given a coddy console app over a stub agent runner

  Scenario: Install a local release after confirmation
    Given the console updater offers release "9.9.9"
    When the console app starts
    Then the screen shows the local update hint for "9.9.9"
    When the operator submits the command "/update"
    Then the terminal shows "Update Coddy"
    And the terminal shows "1.0.0 -> 9.9.9"
    When the operator confirms the update
    Then the terminal shows "Installed 9.9.9. Exit and start coddy again to use it."
    And the local updater installed "9.9.9"

  Scenario: Install and restart a remote release after confirmation
    Given a remote console whose server updater offers release "9.9.9"
    When the remote console starts
    Then the remote screen shows the server update hint for "9.9.9"
    When the remote operator submits "/update server"
    Then the remote terminal shows "Update server"
    When the remote operator confirms the update
    Then the remote server installed "9.9.9"
    And the remote terminal shows "Restart server"
    When the remote operator confirms the update
    Then the remote server restarted into "9.9.9"
    And the remote terminal shows "Restart requested for 9.9.9."
