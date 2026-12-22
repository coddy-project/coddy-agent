Feature: Native image generation in a chat
  Scenario: An explicitly enabled turn generates an assistant image
    Given an OpenAI Responses endpoint returning a generated PNG
    When the caller explicitly enables native image generation
    Then the request includes the native image generation tool
    And the response contains a typed generated image

  Scenario: Codex omits the output recap when the image tool is available
    Given a Codex stream with completed text and an image but an empty final output array
    When the caller explicitly enables native image generation
    Then the answer contains the text and one image without a protocol error
