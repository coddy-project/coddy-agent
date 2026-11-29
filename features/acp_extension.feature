Feature: What an ACP agent asks of its client beyond the core protocol
  An agent may ask its client for more than the Agent Client Protocol names: Cursor's
  agent hands over its plan, its todo list and its questions through methods of its
  own. A provider row lists the extensions that answer such methods in acp.extensions,
  and what the agent hands over lands where Coddy keeps the same things of its own:
  the session's plan, its plan files and the question prompt of the person.

  Scenario: The agent's plan becomes the session's plan
    Given an acp row with the extension "cursor" whose agent hands over the plan "Ship the release" with the steps "Build, Tag"
    When a session asks "plan it"
    Then the agent heard "accepted"
    And the session's plan lists "Build: pending, Tag: pending"
    And the plan "ship-the-release" named "Ship the release" is kept with the session

  Scenario: The agent's todo list moves the session's plan on
    Given an acp row with the extension "cursor" whose agent reports the step "Build" as "completed"
    And the session's plan lists the steps "Build, Tag"
    When a session asks "go on"
    Then the agent heard "accepted"
    And the session's plan lists "Build: completed, Tag: pending"

  Scenario: The agent's question reaches the person
    Given an acp row with the extension "cursor" whose agent asks "Which one?" with the options "Alpha, Beta"
    When a session asks "choose" and the person picks "Beta"
    Then the person was asked "Which one?" with the options "Alpha, Beta"
    And the agent heard "answered"
    And the agent was told the option "Beta"
