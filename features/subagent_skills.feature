Feature: Skills available to a subagent
  A parent can narrow a child's skill set without changing its tools.

  Scenario: Delegation respects the approved skill limits
    Given a frontend subagent allowed to use only the UI review skill
    When the parent delegates to frontend without selecting skills
    Then the child sees only the "ui-review" skill
    When the parent asks frontend for both the UI review and API contract skills
    Then the child sees only the "ui-review" skill

  Scenario: Resume with the last explicit selection until the parent replaces it
    Given a frontend subagent allowed to use only the UI review skill
    When the parent delegates to frontend with an empty skill list
    Then the latest request advertises no skills
    When the parent resumes frontend without selecting skills
    Then the latest request advertises no skills
    When the parent resumes frontend with the "api-contract" skill
    Then the latest request advertises no skills
    When the parent resumes frontend with the "ui-review" skill
    Then the latest request advertises only the "ui-review" skill
