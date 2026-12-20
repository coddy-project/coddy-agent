Feature: Starting a new chat while desktop tabs are streaming
  Scenario: Long replies do not occupy the browser's HTTP connection pool
    Given a desktop that keeps each answer open
    When eight tabs start independent streaming turns outside the HTTP pool
    Then another tab can load the chat page before any answer finishes
