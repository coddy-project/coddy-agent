Feature: Spawn agent tool card
  The chat presents a delegated task as readable agent details.

  Scenario: Inspect a completed agent invocation
    Then the spawn agent card shows its identity, description, multiline prompt, timeout and result

  Scenario: Distinguish a continuation from a new delegation without expanding the card
    Then the tool header identifies a resume in English and Russian

  Scenario: The card offers what its prompt needs and leaves the transcript to the task
    Then a prompt that fits has no More control
    And the More control follows the prompt's overflow as the card resizes

  Scenario: Open a background subagent without a second prompt or launch notice
    Then the task card alone links to the child transcript

  Scenario: Inspect a peer conversation without repeated fields
    Then the inbox shows peers and messages as separate rows
    And a message to a peer uses the same receipt as steering
