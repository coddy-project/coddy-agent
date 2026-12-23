Feature: The model catalogue advertises only usable native image generation
  Scenario Outline: List and retrieve agree on the image tool
    Given a "<provider>" model with image_generation set to <enabled>
    When a client lists and retrieves the model
    Then both responses advertise image generation as <supported>

    Examples:
      | provider | enabled | supported |
      | kimi     | true    | false     |
      | devin    | true    | false     |
      | openai   | true    | true      |
      | codex    | true    | true      |
      | codex    | false   | false     |
