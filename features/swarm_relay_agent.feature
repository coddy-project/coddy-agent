Feature: A relay can serve its own agent at the relay address

  Scenario: A client with a bearer accepted by both services reaches the running agent
    Given a Coddy process serving HTTP and a swarm relay with a shared bearer
    When the client discovers the relay using the shared bearer
    Then the relay advertises its agent
    When the client starts a turn through the relay
    And both addresses list the same local session
    And both addresses return the same host settings
