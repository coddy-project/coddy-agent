Feature: Desktop session workspace ownership
  Scenario: Stale draft workspace does not override a restored session
    Given a restored tab for session "old" with workspace "/stale" and workspace resolution pending
    When a draft tab navigates to session "new"
    Then session frame URLs omit workspace parameters and saved session tabs have no draft workspace state
