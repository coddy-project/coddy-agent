Feature: The HTTP surface exposes subagent runs and definitions
  A subagent run is a background task of the parent session, so the tasks drawer already
  polls it. The REST surface tells the drawer that a task is an agent and which child
  session holds its transcript, keeps child sessions out of the History list,
  lists the definitions a workspace offers with their trust state, and removes a whole
  session tree when the parent goes.

  Scenario: An agent task row names its child session
    Given a running coddy serve server with a session
    And that session started a subagent task for "reviewer" backed by child session "sess_bdd_child"
    When I GET the background tasks of that session
    Then the response lists a task of kind "agent"
    And that task row names the agent "reviewer" and the child session "sess_bdd_child"

  Scenario: Child sessions stay out of the History list
    Given a running coddy serve server with a session
    And a persisted child session "sess_bdd_hidden" spawned by that session
    When I GET the sessions list
    Then the sessions list does not include "sess_bdd_hidden"

  Scenario: A child transcript is readable while the child runs and after it finished
    Given a running coddy serve server with a session
    And a live child session "sess_bdd_live" of that session whose transcript says "child progress"
    When I GET the messages of "sess_bdd_live"
    Then the messages contain "child progress"
    When the child session "sess_bdd_live" is retired
    And I GET the messages of "sess_bdd_live"
    Then the messages contain "child progress"

  Scenario: The catalog lists built-ins and project definitions with their trust state
    Given a running coddy serve server with a session
    And the server workspace has a subagent definition "reviewer" under .coddy/agents
    When I GET the subagent catalog for the server workspace
    Then the catalog names the built-in "explore"
    And the catalog names "reviewer" with scope "project" needing approval
    When I POST trust for the subagent "reviewer" in the server workspace
    And I GET the subagent catalog for the server workspace
    Then the catalog names "reviewer" as trusted

  Scenario: The catalog reads the shared .agents folders of the user and of the project
    Given a running coddy serve server with a session
    And the user's home has a subagent definition "home-helper" under .agents/agents
    And the server workspace has a subagent definition "project-helper" under .agents/agents
    When I GET the subagent catalog for the server workspace
    Then the catalog names "home-helper" with scope "user" as trusted
    And the catalog names "project-helper" with scope "project" needing approval

  Scenario: The catalog carries the bounds each definition declares
    Given a running coddy serve server with a session
    And the server workspace has a bounded subagent definition "reviewer" under .coddy/agents
    When I GET the subagent catalog for the server workspace
    Then the catalog reports the bounds "reviewer" declares

  Scenario: A detached subagent's prompt reaches the clients and is answered through the child session
    Given a running coddy serve server with a session
    And a live child session "sess_bdd_detached" of that session backed by a running subagent task
    And a client is subscribed to the server events
    And the subagent in "sess_bdd_detached" waits for permission to run a command after its parent turn ended
    Then the events stream announces the prompt of child session "sess_bdd_detached" for that session
    When I GET the background tasks of that session
    Then the response lists a task of kind "agent"
    And that task row carries the pending permission of child session "sess_bdd_detached"
    When I answer "allow" to that prompt against the child session "sess_bdd_detached"
    Then the waiting subagent in "sess_bdd_detached" receives "allow"
    And the events stream announces that the prompt of "sess_bdd_detached" is settled
    When I GET the background tasks of that session
    Then the response lists a task of kind "agent"
    And that task row carries no pending permission

  Scenario: Deleting a running child stops its task first
    Given a running coddy serve server with a session
    And a live child session "sess_bdd_running" of that session backed by a running subagent task
    When I DELETE the session "sess_bdd_running"
    Then the subagent task of "sess_bdd_running" is no longer running
    And the session bundle "sess_bdd_running" is gone

  Scenario: Deleting a parent removes a nested descendant that is still running
    Given a running coddy serve server with a session
    And a live child session "sess_bdd_mid" of that session backed by a running subagent task
    And a live child session "sess_bdd_leaf" of "sess_bdd_mid" backed by a running subagent task
    When I DELETE the parent session
    Then the subagent task of "sess_bdd_leaf" is no longer running
    And the session bundles "sess_bdd_mid" and "sess_bdd_leaf" are gone

  Scenario: An operator sends text to a running child and resumes it after it finishes
    Given a running coddy serve server with a messaging subagent
    When I send "adjust your work" directly to the child
    Then the child receives "adjust your work" as steering
    When the messaging subagent finishes
    And I send "continue your work" directly to the child
    Then the same child resumes with "continue your work"

  Scenario: An operator steers a grandchild in its own running turn
    Given a running coddy serve server with a messaging grandchild
    When I send "adjust your review" directly to the child
    Then the child receives "adjust your review" as steering
    When the messaging subagent finishes
    Then the finished nested child does not offer direct messaging

  Scenario: Operator attachments reach the model in the same running child and in a new run
    Given a running coddy serve server with a messaging subagent
    When I send an image attachment directly to the child
    Then the child receives the attachment in the steered run
    When the messaging subagent finishes
    And I send a file attachment directly to the child
    Then the child receives the attachment in the resumed run
    And the messaging subagent finishes

  Scenario: A parent can steer its own active child without resuming it
    Given a running coddy serve server with a messaging subagent
    Then only the parent can steer the messaging child in its current run
    When the messaging subagent finishes
    Then parent steering cannot resume the finished child
