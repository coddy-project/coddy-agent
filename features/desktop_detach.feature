Feature: Separate desktop windows
  Scenario: Move a chat out of the tab strip
    Given a tab with a chosen workspace
    When I drag a chat away from the strip
    Then the chat opens in its own window and each window keeps its own tabs

  Scenario: Drag between open windows
    When I drag a tab onto another window's strip
    Then the tab takes the chosen position without opening another window

  Scenario: Move the last tab of the main window to an existing window
    When I drag the last main tab to another open strip
    Then the source closes without a blank chat and the destination keeps the full row on restart

  Scenario: Close an emptying window with the middle button
    When I middle-click the only tab of a secondary window
    Then the window closes without creating a replacement chat
