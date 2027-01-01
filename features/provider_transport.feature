Feature: A host requires secure provider transport
  Scenario: Model discovery refuses an off-device HTTP endpoint
    Given a custom OpenAI provider using off-device HTTP
    When the embedded host requests its model catalog
    Then the host explains that HTTPS is required
    And no request or authorization header reaches the provider
