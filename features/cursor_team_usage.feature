Feature: Opt in to Cursor team spending
  A separate Team Admin credential reads only the signed-in member when requested.

  Scenario: Check team spending from a saved provider
    Given a signed-in Cursor CLI and a saved provider with an Admin key and proxy
    When Settings explicitly checks team spending
    Then the Admin API receives the key through that proxy
    And Settings receives the member's reported spending and zero limit
