Feature: Runtime capabilities belong to the selected node
  Scenario: A client reads the target through two Swarm relays
    Given an agent with host credentials but no external programs behind two relays
    When the client reads the nested node's info
    Then the node offers session ZIP and built-in Git but no terminal or worktree creation
    And the node keeps protected forwarding out of reach of the relay
