Feature: Display formulas in Markdown replies
  Scenario: An equation spans several lines
    Then a boxed equation with the equals sign on its own line stays one display formula followed by prose

  Scenario: A reply continues after an SVG without a closing Markdown fence
    Then the SVG picture, the following paragraph and the display formula render separately
