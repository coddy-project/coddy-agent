Feature: Connect Cursor from provider settings
  Coddy uses the Cursor CLI profile without handling its credentials.

  Scenario: Sign in with a link, discover models, and sign out
    Given a Coddy server with a fake Cursor CLI
    When Settings starts Cursor sign-in with a draft proxy
    Then the CLI returns a browser link and completes sign-in
    And Settings can discover models with the draft or saved proxy
    And signing out through the CLI clears the connection
