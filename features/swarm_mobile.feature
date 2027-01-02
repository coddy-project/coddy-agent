Feature: Use the swarm from a mobile device
  A phone can use a saved relay connection as a client. A phone running its
  own agent can also join a relay without advertising a listening address.

  Scenario: Chat with the relay agent from the mobile app
    Given the mobile host has saved a protected connection to a relay with its own agent
    When the app discovers the relay using the host route without a bearer of its own
    Then the app sees that the relay offers chat
    When the user sends a message to the relay through the app
    Then the app can reopen the same conversation on the relay and read the reply

  Scenario: Two mobile agents join one relay over outbound tunnels
    Given a relay accepting mobile agents
    When the agents on two phones join it without advertising their addresses
    Then the relay lists both phones online on distinct tunnels
    When the controller gives each phone a different task
    Then the controller receives each phone's own answer and session
