Feature: Wayland sharing belongs to a chat, not to a tool call
  Scenario: Keep one selected monitor across scripts and turns
    Given a chat with an approved Wayland monitor
    When one script reads twice and releases the desktop
    And the next turn reads the desktop in a new call
    Then the chat uses one portal and one stream until it closes
