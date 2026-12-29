Feature: Wayland desktop settings
  Scenario: Keep the current chat's Wayland timeout across a Settings save
    Given Wayland is configured with an idle timeout of 120 seconds
    When Settings saves the configuration through the JSON editor
    Then the reloaded Wayland idle timeout is 120 seconds
