Feature: Prepare the request on the route that sends it
  Scenario: A Responses fallback does not disable Chat Completions compaction
    Given a Chat Completions primary with a static Responses fallback
    Then the primary receives compacted history after crossing the threshold without switching routes

  Scenario: An unavailable Responses primary does not disable Chat Completions compaction
    Given an unavailable static Responses primary with a Chat Completions fallback
    Then the fallback receives compacted history on its next step after crossing its threshold

  Scenario: Runtime details stay available without readers
    Given a dynamic Responses request with no checklist or background readers
    Then the request carries the checklist and task details only as user data

  Scenario Outline: An inflated local estimate does not discard the cached prefix
    Given the Chat Completions <route> reports fewer input tokens than estimated
    Then the next request keeps the original prefix despite crossing the local estimate threshold

    Examples:
      | route    |
      | primary  |
      | fallback |

  Scenario: The first batch of reads would break a prefix near a fold
    Given a measured Chat Completions prefix with 5 large tool results near the local fold threshold
    Then the next read preserves the prefix until the next batch or compaction
