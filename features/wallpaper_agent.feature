Feature: Agent wallpaper proposal
  A wallpaper proposal requires confirmation in the live web UI.

  Scenario: Propose a workspace raster as wallpaper
    Given a workspace containing a raster picture
    When the agent proposes the picture as wallpaper
    Then the proposal references a session artifact and requires confirmation
