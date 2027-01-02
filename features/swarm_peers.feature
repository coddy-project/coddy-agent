Feature: Direct peers talk through their shared relay

  Scenario: Joined siblings discover each other and exchange a message without connecting directly
    Given a peer relay named "team" with separate pairing and client credentials
    And "alice" and "bob" are live registrations on that relay
    When "alice" lists her peers
    Then the relay names itself "team" and lists only "bob" as a peer agent
    When "alice" sends "Build is ready" to "bob" through the relay
    Then "bob" receives "Build is ready" from "alice"
    And "bob" sees an empty inbox on the next read
