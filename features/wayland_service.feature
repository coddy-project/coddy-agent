Feature: Computer Use in a user service
  Scenario: Wayland login after Coddy starts
    Given Coddy started without a display on the user bus
    When the user manager imports a Wayland session
    Then automatic and explicit Wayland capture request portal consent without a restart
