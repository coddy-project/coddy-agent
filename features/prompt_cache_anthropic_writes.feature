Feature: Anthropic prompt cache writes
  Scenario: The default request writes a five-minute cache entry
    When Anthropic reports 100000 cache writes for a default completion
    Then the cache markers omit the TTL
    And statistics estimate 25 cents for the call

  Scenario: A provider opts into an hour between turns
    When Anthropic reports 100000 cache writes for a one-hour stream
    Then the cache markers request one hour
    And statistics estimate 40 cents for the call
