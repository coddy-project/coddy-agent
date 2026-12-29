Feature: Wayland stream capture
  Scenario: Read the selected monitor twice in one script
    Given the user shared one monitor to the right of the primary screen
    When the script captures two frames from that monitor
    Then the script sees both updates without a Screenshot request and releases the stream
