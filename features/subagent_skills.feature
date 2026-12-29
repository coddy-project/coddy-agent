Feature: Skills available to a subagent
  A subagent sees the skills for its own task. The parent's explicit list
  replaces the default from the definition without changing the tools.

  Scenario: Delegate with the default skills and with a replacement list
    Given a frontend subagent with only the UI review skill by default
    When the parent delegates to frontend without selecting skills
    Then the child sees only the "ui-review" skill
    When the parent delegates to frontend with the "api-contract" skill
    Then the child sees only the "api-contract" skill

  Scenario: Resume with the last explicit selection until the parent replaces it
    Given a frontend subagent with only the UI review skill by default
    When the parent delegates to frontend with an empty skill list
    Then the latest request advertises no skills
    When the parent resumes frontend without selecting skills
    Then the latest request advertises no skills
    When the parent resumes frontend with the "api-contract" skill
    Then the latest request advertises only the "api-contract" skill
