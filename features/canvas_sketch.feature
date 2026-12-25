Feature: Ask Coddy about a saved sketch
  Scenario Outline: Choose a result for a sketch
    Given a saved sketch on an empty canvas
    When the person sends the sketch with a description and a PNG
    And answers the agent's question with "<result>"
    Then the board has a "<result>" in a group right of the sketch with an edge from the sketch
    And the sketch node and its SVG are unchanged

    Examples:
      | result          |
      | Mermaid diagram |
      | movable diagram |
      | live page       |
      | SVG picture     |

  Scenario: Apply marks to a Mermaid card and a diagram of nodes
    Given a saved sketch marking a Mermaid card, two nodes and their edge
    When the person sends the sketch with a description and a PNG
    And answers the agent's question with "Change what it marks"
    Then one canvas edit changes the Mermaid source and both nodes and removes the crossed edge
    And the sketch node and its SVG are unchanged
    And one undo restores the entire marked diagram
