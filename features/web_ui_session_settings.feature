Feature: The composer's mode, model and level belong to the session on screen
  The web UI keeps one set of selectors for the whole tab, and a prompt carries
  from them the mode (the top-level model), metadata.model and
  metadata.reasoning, which the server applies to the session and keeps. A new
  chat starts with the mode, model and reasoning level last picked in the
  browser. Send waits for an existing session's own settings snapshot.

  Scenario: New chats remember explicit picks and stored chats keep their settings
    Then a new chat keeps Plan and the reasoning level picked in an existing session
    And a new chat keeps Ask and the reasoning level picked in an existing session
    And a new chat keeps Agent and the reasoning level picked in an existing session
    And the picked mode survives reopening the app and viewing another session
    And a mode picked on the start page creates the chat in that mode
    And a prompt sent while the opened session's settings are read carries nothing of the previous session
    And a mode picked in a session is sent with its next prompt, and stays in that session
    And picking a running chat in History keeps its messages and restores its settings
