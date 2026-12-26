Feature: Navigate a board without editing its .canvas file
  A reader can inspect a folded group or follow a path through the board
  without saving the temporary view.

  Scenario: Find a card on a read-only board
    Then choosing a search result reveals its folded group without a write

  Scenario: Present the path from the saved start slide
    Then the reader can follow the edges to the last slide and go back without a write
