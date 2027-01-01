Feature: A scheduled check can leave work in an ordinary chat without a connected client
  Scenario: A cron job finds a chat on disk and leaves it working after the run is cleared
    Given a scheduler with a job "ci" scheduled "* * * * *"
    And the operator authorized chat handoffs for this job and folder
    And an unloaded chat about PR 471 remembers the failing test
    When the scheduled check searches History and hands off PR 471
    Then the run records acceptance before the chat answers
    When the runs of "ci" are cleared
    Then the answer in History uses the failing test from the earlier conversation

  Scenario: A later run can find the new conversation started by a manual check
    Given a scheduler with a job "ci" scheduled "* * * * *"
    And the operator authorized chat handoffs for this job and folder
    When a manual check starts a new chat for PR 471 and retries the same request
    Then the run records acceptance before the chat answers
    And the new conversation appears once in History
    When the scheduled check searches History and hands off PR 471
    Then the run records acceptance before the chat answers
    And the follow-up appears once in the same conversation
