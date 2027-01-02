Feature: A relay can serve its own agent at the relay address

  Scenario: A client with a bearer accepted by both services reaches the running agent
    Given a Coddy process serving HTTP and a swarm relay with a shared bearer
    When the client discovers the relay using the shared bearer
    Then the relay advertises its agent
    When the client starts a turn through the relay
    And both addresses list the same local session
    And both addresses return the same host settings

  Scenario: A remote agent receives both worker results through the relay agent
    Given a scripted swarm with a remote agent, a relay agent, and two workers
    When the remote agent asks the relay agent to delegate to both workers
    Then the remote agent receives the distinct results of both workers

  Scenario: A background worker wakes only the session that dispatched it
    Given a scripted swarm with a remote agent, a relay agent, and two workers
    When the user dispatches a blocked background worker with notification from the relay agent
    And the user opens a new chat
    And the background worker finishes
    Then only the original session wakes with the original task ID and worker result without another user message
