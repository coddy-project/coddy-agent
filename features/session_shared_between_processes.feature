Feature: A session shared by two processes over one home
  An HTTP client and the Telegram gateway each keep a session in memory once
  both hold it: the client shows it, the chat /resume'd it. The turn lock keeps
  their turns apart, and a turn re-reads what the other process wrote before it
  starts, so neither answers on a stale history nor writes that history back
  over the other one's turn.

  Background:
    Given a session held live by the HTTP client and the gateway
    And the HTTP client ran a turn "one"

  Scenario: A turn begins on the history the other process wrote
    When the HTTP client runs a turn "two"
    And the gateway runs a turn "three"
    Then the gateway's turn began on 4 messages
    And the transcript on disk is "one | http: one | two | http: two | three | gateway: three"

  Scenario: A settings change in the process that fell behind leaves the newer transcript alone
    When the HTTP client runs a turn "two"
    And the gateway switches the session to "plan" mode
    Then the transcript on disk is "one | http: one | two | http: two"
    And the session on disk is in "plan" mode

  Scenario: A turn sees a mode changed by the other process without a new message
    When the HTTP client switches the session to "plan" mode
    And the gateway runs a turn "two"
    Then the gateway's turn began in "plan" mode
    And the session on disk is in "plan" mode

  Scenario: A stale process can save its plan without replacing the newer transcript
    When the HTTP client runs a turn "two"
    And the HTTP client switches the session to "plan" mode
    And the gateway replaces the plan with "review cross-process history"
    Then the active plan on disk is "review cross-process history"
    And the transcript on disk is "one | http: one | two | http: two"
    And the session on disk is in "plan" mode

  Scenario: A plan save keeps a mode changed without a new message
    When the HTTP client switches the session to "plan" mode
    And the gateway replaces the plan with "review cross-process history"
    Then the active plan on disk is "review cross-process history"
    And the session on disk is in "plan" mode
    When the gateway runs a turn "two"
    Then the gateway's turn began in "plan" mode
