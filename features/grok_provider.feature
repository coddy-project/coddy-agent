Feature: Grok CLI subscription

  Scenario: a fresh login is sent with the client version and is not refreshed
    Given a grok provider whose CLI login is still fresh
    When a completion is requested
    Then the request carries the client version and the login bearer
    And the auth file is unchanged
