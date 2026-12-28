Feature: Settings fetches the reasoning levels a model id offers
  The settings form asks GET /coddy/config/reasoning-levels which levels
  the composer would offer without a reasoning_levels override. For a saved
  Codex provider the gateway reads the account catalog, falling back to the
  API model id when needed. The model being edited need not be saved yet.

  Scenario: A Qwen3 model id offers the standard reasoning tiers
    Given a coddy server with an "openai" provider named "valera"
    When the settings form fetches the reasoning levels for "valera/qwen3.8-27b"
    Then the gateway answers with the levels "low,medium,high"
    And the answer reports the levels as detected

  Scenario: A codex-backed gpt-5 id offers none in place of minimal
    Given a coddy server with a "codex" provider named "codex"
    When the settings form fetches the reasoning levels for "codex/gpt-5.5"
    Then the gateway answers with the levels "none,low,medium,high"
    And the answer reports the levels as detected

  Scenario: A model without reasoning support answers with an empty list
    Given a coddy server with an "openai" provider named "valera"
    When the settings form fetches the reasoning levels for "valera/gpt-4o"
    Then the gateway answers with no levels
    And the answer reports the levels as not detected

  Scenario: A codex provider that is not saved yet already gets the codex tiers
    Given a coddy server with an "openai" provider named "valera"
    When the settings form fetches the reasoning levels for "brand-new/gpt-5.5" of a "codex" provider
    Then the gateway answers with the levels "none,low,medium,high"
    And the answer reports the levels as detected

  Scenario: An acp agent reports the thought levels of the model it is on
    Given a coddy server with an "acp" provider named "cursor" whose agent is on "grok-4.7" with thought levels "low,medium,high"
    When the settings form fetches the reasoning levels for "cursor/grok-4.7"
    Then the gateway answers with the levels "low,medium,high"
    And the answer reports the levels as detected

  Scenario: A saved Codex provider advertises levels for a new model family
    Given a coddy server with a "codex" provider named "codex"
    And its catalog offers "low,medium,high,xhigh,max,ultra" for "new-model"
    When the settings form fetches the reasoning levels for "codex/new-model" of a "codex" provider
    Then the gateway answers with the levels "low,medium,high,xhigh,max,ultra"
    And the answer reports the levels as detected
