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

  Scenario: A parent stays busy while delegated work outlives its turn
    Given a chat with a running subagent and a command started by that subagent
    When I open the dashboard
    Then "sess_parent" is shown as "background"
    And "sess_worker" is not shown
    When the subagent finishes but its command keeps running
    And I open the dashboard
    Then "sess_parent" is shown as "background"
    When the remaining command finishes without requesting a new turn
    And I open the dashboard
    Then "sess_parent" is shown as "idle"
