Feature: Structured tool cards
  The transcript presents known tool calls, and the calls of MCP servers, as
  readable actions and results instead of their JSON arguments over the raw
  text the tool wrote for the model.

  Scenario: Built-in actions are readable in the transcript and at approval time
    Then every built-in tool has an action label in each language
    And the browser call and permission show the same localized action and destination
    And a call with fields does not repeat the summary in a box title

  Scenario: A model switch names its settings
    Then the model switch card shows the model, reasoning and lifetime

  Scenario: An HTTP exchange is readable
    Then the HTTP card separates the request and response and masks credentials
    And the HTTP card names the real address, the proxy and the certificate check

  Scenario: Background work is identifiable
    Then the background task card lists task ids and states
    And the preview server card links to its address

  Scenario: Background work in a disclosure uses the task panel layout
    Then a command shows the task row inside the disclosure
    And a subagent shows the task row inside the disclosure
    And a command launch expands and folds inside one task card
    And the list uses the task panel rows without controls
    And a status check keeps the status at the time and the output
    And the output uses the same open task card as the panel

  Scenario: A parent sends an instruction to a running subagent
    Then a steering call shows the recipient, message, queue receipt and transcript link

  Scenario: Read the results of several swarm assignments
    Then the swarm card pairs each task with its node and answer without raw JSON

  Scenario: Read a message from a swarm peer
    Then the inbox card shows the sender and the literal message in a peer row

  Scenario: Documentation presents references and sections
    Then the documentation search card lists matching sections
    And the documentation read card renders the section with a link to the reader

  Scenario: Design plans retain their structure
    Then the plan cards show the list, document and saved identity

  Scenario: Session filing, configuration and memory read as fields
    Then the session filing card shows the title, the tags and what changed
    And the configuration card shows its answer as fields
    And the memory cards render notes and list hits

  Scenario: An MCP server's call reads as fields and its answer as what it is
    Then the MCP card shows its arguments and a JSON answer as fields
    And the MCP card renders a Markdown answer as a document

  Scenario: A card shows the numbers a server sent, not the ones JavaScript can hold
    Then the MCP card shows an id past 2^53 and a repeated key as the server wrote them
    And the MCP card shows a JSON array answer as the server's own text, indented

  Scenario: A long command on a phone keeps its output below it
    Then the phone cap never reaches a command block
