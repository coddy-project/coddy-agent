Feature: Update Coddy from Telegram
  An administrator can install a release and request a restart from the chat.

  Scenario: Install and restart an available release
    Given a Telegram admin and an available update
    When the admin asks for an update and presses Update
    Then the bot offers a restart and warns about running sessions
    When the admin presses Restart now
    Then the restart is requested and the next process reports the version
