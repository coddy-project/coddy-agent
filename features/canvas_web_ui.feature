Feature: Navigate a board and position cards
  Moving the view leaves the file alone. Moving a selected card saves its position.

  Scenario: Pan from empty space
    Then a mouse pan keeps the browser from dragging selected text
    And the arrow keys pan without writing to the board

  Scenario: Position a card at any zoom
    Then holding an arrow moves the selected card one pixel at a time in one edit

  Scenario: Find a card on a read-only board
    Then choosing a search result reveals its folded group without a write

  Scenario: Present the path from the saved start slide
    Then the reader can follow the edges to the last slide and go back without a write

  Scenario: Refer to several page elements in one message
    Then the chat composer opens over the board with removable inline picks

  Scenario: Undo a drawing step without leaving Draw
    Then the undo arrow removes only the last mark and Exit asks before discarding the rest
