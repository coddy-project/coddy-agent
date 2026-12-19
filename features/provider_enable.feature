Feature: Pause a provider without deleting it
  providers[].enable: false keeps a provider row, its credentials and its models[]
  entries in config.yaml, and hides the provider's models from every model picker.
  A request naming one of them is refused with a message naming the row and the key,
  and turning the row back on offers the models again.

  Scenario: A switched-off provider's models leave the model listing
    Given a configuration whose provider "paused" is switched off
    When a client asks for the model listing
    Then the listing offers "live/qwen"
    And the listing offers no "paused/qwen"

  Scenario: The switched-off row stays in the configuration with its credentials
    Given a configuration whose provider "paused" is switched off
    When the settings screen reads the configuration
    Then the provider "paused" is listed as switched off with its api key
    And the logical model "paused/qwen" is still configured

  Scenario: A direct request naming a model of a switched-off provider is refused
    Given a configuration whose provider "paused" is switched off
    When a client posts a chat completion for "paused/qwen"
    Then the request is refused with a message naming "paused" and the key providers[].enable

  Scenario: Turning the row back on brings its models back
    Given a configuration whose provider "paused" is switched off
    When the operator saves the row with enable true
    And a client asks for the model listing
    Then the listing offers "paused/qwen"
