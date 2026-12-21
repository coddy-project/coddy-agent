Feature: Expand a wide Markdown table into the free room beside the transcript column

  A Markdown table wider than the transcript column scrolls inside its own frame.
  Where the chat area leaves free room beside that column, the reader can widen the
  table into the room and back.

  @ui
  Scenario: A wide table expands into the free room beside the column
    Given a table wider than the transcript column and free room beside the column
    Then the table offers an expand control that widens the frame symmetrically into the room
    And long cell text wraps to fit the expanded frame
    And the expanded control offers to collapse the table back into the column
    And pressing the control again returns the table to the column
