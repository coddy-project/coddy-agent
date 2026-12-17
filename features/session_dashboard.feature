Feature: Session dashboard
  The dashboard of one server sorts its sessions by what they are doing now.

  Scenario: Sessions land in the dashboard columns
    Given a server holding a session waiting for permission
    And a session whose last turn failed
    And a session finished an hour ago
    And a session finished two days ago
    And a subagent of the session finished an hour ago
    When I open the dashboard
    Then "sess_waiting" is shown as "waiting"
    And "sess_failed" is shown as "error"
    And "sess_recent" is shown as "idle"
    And "sess_old" is not shown
    And "sess_child" is not shown

  Scenario: Cards show the branch of their own checkout
    Given sessions in a main checkout and its linked worktree
    When I open the dashboard
    Then "sess_main" shows branch "main"
    And "sess_linked" shows branch "feature/dashboard"
