Feature: Cancel a pending Codex device sign-in without signing out
  Scenario: Approval after cancellation leaves the existing credential in place
    Given a pending Codex device login for a row with a managed credential
    When I cancel that Codex device login over REST
    And I approve it at the issuer afterwards
    Then the existing managed Codex credential is unchanged
