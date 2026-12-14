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
