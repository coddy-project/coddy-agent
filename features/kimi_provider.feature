Feature: Kimi Code credentials serve Coddy's agent
  A Kimi Code subscription supplies the model and usage data to Coddy. Its
  device authorization, credential storage, model catalog and inference use
  the selected region. The stand uses synthetic credentials and no network.

  Scenario: A managed global subscription signs in and answers a model request
    Given a Kimi subscription stand in the global region
    When the operator completes the Kimi device authorization
    Then Coddy stores its own credential for the global region
    And the subscription model catalog uses that credential
    And the subscription usage contains its independent limits
    When Coddy sends a model request with its stored credential
    Then the model answers with the stand's response

  Scenario: A Kimi Code API key answers a model request
    Given a Kimi subscription stand in the global region
    When Coddy sends a model request with a Kimi Code API key
    Then the model answers with the stand's response

  Scenario: A model row's temperature stays out of a subscription request
    Given a Kimi subscription stand in the global region
    When Coddy sends a model request for a model row that configures a temperature
    Then the subscription request carries no temperature and the model answers

  Scenario: Every subscription request follows the configured provider proxy
    Given a Kimi provider configured with a local proxy
    When Coddy starts authorization, polls the device and requests refresh, discovery, usage and inference
    Then each request reaches the configured proxy

  Scenario: A China subscription follows the configured provider proxy
    Given a China Kimi provider configured with a local proxy
    When Coddy starts authorization, polls the device and requests refresh, discovery, usage and inference
    Then each China request reaches the configured proxy

  Scenario: Platform requests follow the configured provider proxy
    Given a Kimi Platform provider configured with a local proxy
    When Coddy requests Platform discovery and inference in both regions
    Then each Platform request reaches the configured proxy

  Scenario: A streamed tool call without a provider id keeps its result
    Given a Kimi subscription stand in the global region
    When Kimi streams a named tool call without an id
    Then Coddy sends the tool result with the id it announced

  Scenario: Stopping a request during token rotation preserves the Kimi sign-in
    Given a Kimi subscription stand in the global region
    When the caller cancels after Kimi accepts a token refresh
    Then the next request uses the rotated credential without signing in again
