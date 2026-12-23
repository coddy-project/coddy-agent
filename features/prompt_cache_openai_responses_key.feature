Feature: An OpenAI Responses model sends its conversation's prompt cache key
  A Responses request can carry prompt_cache_key, the standard hint that groups
  requests sharing a reusable prefix. Coddy derives it from the conversation id
  and sends it in the request body, so the provider can route related requests
  to the same prompt cache.

  Scenario: Two turns of one session send the same prompt cache key
    Given an OpenAI Responses model behind a local server
    When one session sends two turns
    Then the requests carry the same prompt cache key
    And the prompt cache key differs from the session id

  Scenario: Two sessions send different prompt cache keys
    Given an OpenAI Responses model behind a local server
    When two sessions send a turn each
    Then the requests carry different prompt cache keys
