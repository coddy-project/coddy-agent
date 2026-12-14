Feature: Responses terminal recovery
  Replay capture limits must not prevent a validated tool call from running.
  An empty reasoning summary part must not interrupt a completed response.

  Scenario: A completed tool call follows reasoning too large to replay
    When a completed Responses stream reports oversized reasoning and a tool call through indexed done items
    Then the validated tool call is delivered once without replaying the oversized output

  Scenario: A completed summary ends with an empty part
    When a completed Responses stream ends its reasoning with an empty summary part
    Then the visible reasoning has no trailing separator and the validated tool call is delivered once

  Scenario: A gateway omits the item ID on one argument fragment
    When the Responses stream sends argument fragments with the same output index and only one item ID
    Then the validated tool call is delivered once and the completed output is retained for replay
