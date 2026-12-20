Feature: Subscription quotas use the shared account usage panel
  Codex, Devin, Pi and OpenCode Go subscriptions expose quota windows rather than a number of
  remaining prompts. Every surface reads the provider's reported percentages
  and reset times through the same cached provider usage endpoint.

  @http
  Scenario: A Codex subscription reports its plan and quota windows
    Given a subscription usage server for "codex"
    When I read the subscription usage over REST
    Then the subscription usage names the plan "plus"
    And the subscription has a "session" window labelled "5h" at 84 percent
    And the subscription has a "week" window labelled "week" at 37 percent
    And the subscription windows carry reset times without invented request counts
    And subscription credentials were used upstream but never returned

  @http
  Scenario: Finishing a Codex turn publishes fresh subscription usage
    Given a subscription usage server for "codex"
    When a subscription prompt turn finishes
    Then the subscription usage update names the plan "plus"
    When I read the subscription usage over REST
    Then the subscription has a "session" window labelled "5h" at 84 percent

  @http
  Scenario: A Devin subscription reports its plan and quota windows
    Given a subscription usage server for "devin"
    When I read the subscription usage over REST
    Then the subscription usage names the plan "Pro"
    And the subscription has a "day" window labelled "day" at 77 percent
    And the subscription has a "week" window labelled "week" at 13 percent
    And the subscription windows carry reset times without invented request counts
    And subscription credentials were used upstream but never returned

  @http
  Scenario: Finishing a Devin turn publishes fresh subscription usage
    Given a subscription usage server for "devin"
    When a subscription prompt turn finishes
    Then the subscription usage update names the plan "Pro"
    When I read the subscription usage over REST
    Then the subscription has a "day" window labelled "day" at 77 percent

  @http
  Scenario: Statistics and the active model share the OpenCode Go subscription windows
    Given a subscription usage server for "opencode"
    When I read the provider limits in Statistics
    Then the subscription has a "session" window labelled "5h" at 0 percent
    And the subscription has a "week" window labelled "week" at 12 percent
    And the subscription has a "month" window labelled "month" at 56 percent
    And the subscription windows carry reset times without invented request counts
    And subscription credentials were used upstream but never returned
    When I read the subscription usage over REST
    Then the subscription has a "month" window labelled "month" at 56 percent
    And the subscription was read upstream once

  @http
  Scenario: Pi reports one shared Google AI Ultra month across Statistics and the active model
    Given a subscription usage server for "acp"
    When I read the provider limits in Statistics
    Then the subscription usage names the plan "Google AI Ultra"
    And the subscription has a "month" window labelled "month" at 60 percent
    And the subscription windows carry reset times without invented request counts
    And subscription credentials were used upstream but never returned
    When I read the subscription usage over REST
    Then the subscription has a "month" window labelled "month" at 60 percent
    And the subscription was read upstream once
    And Pi was called once
