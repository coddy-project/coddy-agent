Feature: Agents delegate work through a swarm relay
  A client uses a configured relay by name. It can ask the relay's own
  agent to coordinate work, or address workers through their mount paths.

  Scenario: Ask two workers and continue one conversation
    Given a configured relay named "office" with two workers
    When the agent discovers the workers through "office"
    Then it can see the routes "east" and "inner/west"
    When it delegates a different task to each worker in parallel
    Then the answers identify each worker and its session in request order
    And it can send a follow-up to the second session

  Scenario: Let the remote relay coordinate
    Given a configured relay named "office" with two workers
    When the agent sends a task to "office" without naming a worker
    Then the answer comes from the relay's own agent

  Scenario: Wait for an individual worker after the dispatching turn ends
    Given a configured relay named "office" with two workers
    When the controller delegates in the background without requesting a wake
    Then the next turn can collect the worker's answer by task ID

  Scenario: Keep the available worker's answer when its partner is offline
    Given a configured relay named "office" with two workers
    And the east worker is offline
    When it delegates a different task to each worker in parallel
    Then the controller sees an error for east and the answer and session for inner/west
