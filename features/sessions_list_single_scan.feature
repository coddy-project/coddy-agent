Feature: List sessions with one History scan
  Scenario: History shares its global scan
    Given a stored conversation and its subagent
    When I list History
    Then the HTTP response contains "sess_example" and global active count 0
    And the history row identifies workspace group "Project suite"
    And the listing selection uses one filesystem scan

  Scenario: Folder headings cover matching conversations beyond the page
    Given matching chats in two folders and an unrelated chat
    When I request one matching chat with folder headings
    Then the first page lists one chat and identifies the other matching folder
