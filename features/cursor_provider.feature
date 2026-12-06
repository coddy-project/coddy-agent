Feature: What the Cursor agent asks of its client
  A Cursor provider receives plans, todo lists and questions through Cursor's ACP
  methods. They reach the session's plan, plan files and the person's question prompt.

  Scenario: The agent's plan becomes the session's plan
    Given a Cursor provider whose agent hands over the plan "Ship the release" with the steps "Build, Tag"
    When a session asks "plan it"
    Then the agent heard "accepted"
    And the session's plan lists "Build: pending, Tag: pending"
    And the plan "ship-the-release" named "Ship the release" is kept with the session

  Scenario: The agent's todo list moves the session's plan on
    Given a Cursor provider whose agent reports the step "Build" as "completed"
    And the session's plan lists the steps "Build, Tag"
    When a session asks "go on"
    Then the agent heard "accepted"
    And the session's plan lists "Build: completed, Tag: pending"

  Scenario: The agent's question reaches the person
    Given a Cursor provider whose agent asks "Which one?" with the options "Alpha, Beta"
    When a session asks "choose" and the person picks "Beta"
    Then the person was asked "Which one?" with the options "Alpha, Beta"
    And the agent heard "answered"
    And the agent was told the option "Beta"
