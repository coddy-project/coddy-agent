Feature: Each provider reaches its server the way its own proxy setting says
  A provider row follows the proxy the environment of the Coddy process names
  (HTTPS_PROXY, HTTP_PROXY, NO_PROXY) unless providers[].proxy says otherwise:
  "none" connects directly and ignores that proxy, and a proxy URL sends the
  row's requests through that proxy instead. Leaving the key out, or writing
  "inherit", keeps the behaviour Coddy always had. The setting covers every
  request the row makes - completions, model lists, account usage, sign-ins,
  token refreshes and sign-outs, and for a neuraldeep row the command safety
  check's decisions - and belongs to its row alone, so a provider
  that needs a proxy and one that must go direct live side by side in one
  config.

  # Login reads both the hub tier and the gateway's decision model catalog.
  Scenario Outline: Every request of a neuraldeep provider follows the provider's setting
    Given the environment names a proxy for every request
    And a "neuraldeep" provider "hub" <setting>
    When "hub" is asked for a completion, its model list, its account usage, a command safety decision and its auth flow
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "hub" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 12                      | 0                     | 0        |
      | with proxy "inherit"    | 12                      | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 12       |
      | with a proxy of its own | 0                       | 12                    | 0        |

  Scenario Outline: Every request of a codex provider follows the provider's setting
    Given the environment names a proxy for every request
    And a "codex" provider "cx" <setting>
    When "cx" is asked for a completion, its model list, its account usage, a token refresh, a device sign-in and a config apply
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "cx" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 8                       | 0                     | 0        |
      | with proxy "inherit"    | 8                       | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 8        |
      | with a proxy of its own | 0                       | 8                     | 0        |

  Scenario Outline: Every request of a devin provider follows the provider's setting
    Given the environment names a proxy for every request
    And a "devin" provider "dv" <setting>
    When "dv" is asked for a credential check, its model list, a chat answer, its account usage and a sign-in
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "dv" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 7                       | 0                     | 0        |
      | with proxy "inherit"    | 7                       | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 7        |
      | with a proxy of its own | 0                       | 7                     | 0        |

  Scenario Outline: Every request of an openai provider follows the provider's setting
    Given the environment names a proxy for every request
    And a "openai" provider "oai" <setting>
    When "oai" is asked for a completion, its model list and its account usage
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "oai" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 3                       | 0                     | 0        |
      | with proxy "inherit"    | 3                       | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 3        |
      | with a proxy of its own | 0                       | 3                     | 0        |

  Scenario Outline: The opt-in OpenAI Responses transport follows the provider's setting
    Given the environment names a proxy for every request
    And an "openai" provider "oai" <setting>
    When "oai" is asked for a Responses completion and stream
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "oai" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 2                       | 0                     | 0        |
      | with proxy "inherit"    | 2                       | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 2        |
      | with a proxy of its own | 0                       | 2                     | 0        |

  Scenario Outline: Every request of an anthropic provider follows the provider's setting
    Given the environment names a proxy for every request
    And a "anthropic" provider "ant" <setting>
    When "ant" is asked for a completion and its model list
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "ant" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 2                       | 0                     | 0        |
      | with proxy "inherit"    | 2                       | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 2        |
      | with a proxy of its own | 0                       | 2                     | 0        |

  Scenario Outline: Every OpenCode API family, stream and catalog request follows the provider's setting
    Given the environment names a proxy for every request
    And an "opencode" provider "oc" <setting>
    When "oc" is asked for all OpenCode protocols and streams, its model list and a login config apply on "<gateway>"
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "oc" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | gateway | setting                 | through the environment | through its own proxy | directly |
      | Go      | without a proxy setting | 14                      | 0                     | 0        |
      | Go      | with proxy "inherit"    | 14                      | 0                     | 0        |
      | Go      | with proxy "none"       | 0                       | 0                     | 14       |
      | Go      | with a proxy of its own | 0                       | 14                    | 0        |
      | Console | without a proxy setting | 14                      | 0                     | 0        |
      | Console | with proxy "inherit"    | 14                      | 0                     | 0        |
      | Console | with proxy "none"       | 0                       | 0                     | 14       |
      | Console | with a proxy of its own | 0                       | 14                    | 0        |

  Scenario Outline: OpenCode account login and refresh follow the provider's setting
    Given the environment names a proxy for every request
    And an "opencode" provider "account" <setting>
    When "account" signs in an OpenCode account, refreshes it, reads Go usage, lists models and chats
    Then every answer comes back
    And the environment's proxy carried <through the environment> requests
    And the own proxy of "account" carried <through its own proxy> requests
    And the provider's servers were reached directly <directly> times

    Examples:
      | setting                 | through the environment | through its own proxy | directly |
      | without a proxy setting | 9                       | 0                     | 0        |
      | with proxy "inherit"    | 9                       | 0                     | 0        |
      | with proxy "none"       | 0                       | 0                     | 9        |
      | with a proxy of its own | 0                       | 9                     | 0        |

  Scenario: A proxy URL on one provider leaves the direct provider next to it alone
    Given the environment names a proxy for every request
    And an "openai" provider "remote" with a proxy of its own
    And an "openai" provider "local" with proxy "none"
    When "remote" is asked for a completion
    And "local" is asked for a completion
    Then every answer comes back
    And the own proxy of "remote" carried 1 request
    And the own proxy of "local" carried 0 requests
    And the environment's proxy carried 0 requests
    And the provider's servers were reached directly 1 time

  Scenario Outline: Kimi subscription requests follow the provider proxy
    Given the environment names a proxy for every request
    And a "kimi" provider "kimi" <setting>
    When "kimi" signs in, refreshes, lists subscription models, reads usage and chats with all three streams
    Then every answer comes back
    And the environment's proxy carried <environment> requests
    And the own proxy of "kimi" carried <own> requests
    And the provider's servers were reached directly <direct> times

    Examples:
      | setting                 | environment | own | direct |
      | without a proxy setting | 9           | 0   | 0      |
      | with proxy "inherit"    | 9           | 0   | 0      |
      | with proxy "none"       | 0           | 0   | 9      |
      | with a proxy of its own | 0           | 9   | 0      |

  Scenario Outline: Kimi Platform discovery and inference follow the provider proxy
    Given the environment names a proxy for every request
    And a "kimi" provider "platform" <setting>
    When "platform" lists Platform models and chats
    Then every answer comes back
    And the environment's proxy carried <environment> requests
    And the own proxy of "platform" carried <own> requests
    And the provider's servers were reached directly <direct> times

    Examples:
      | setting                 | environment | own | direct |
      | without a proxy setting | 2           | 0   | 0      |
      | with proxy "inherit"    | 2           | 0   | 0      |
      | with proxy "none"       | 0           | 0   | 2      |
      | with a proxy of its own | 0           | 2   | 0      |

  Scenario Outline: Native image generation follows the OpenAI provider proxy
    Given the environment names a proxy for every request
    And an "openai" provider "images" <setting>
    When "images" is explicitly asked for native image generation
    Then every answer comes back
    And the environment's proxy carried <environment> requests
    And the own proxy of "images" carried <own> requests
    And the provider's servers were reached directly <direct> times

    Examples:
      | setting                 | environment | own | direct |
      | without a proxy setting | 1           | 0   | 0      |
      | with proxy "inherit"    | 1           | 0   | 0      |
      | with proxy "none"       | 0           | 0   | 1      |
      | with a proxy of its own | 0           | 1   | 0      |

  Scenario Outline: Pi Google AI Ultra quota read follows the ACP provider proxy
    Given the environment names a proxy for every request
    And an "acp" provider "pi" <setting>
    When "pi" is asked for its Google AI Ultra account usage
    Then every answer comes back
    And the environment's proxy carried <environment> requests
    And the own proxy of "pi" carried <own> requests
    And the provider's servers were reached directly <direct> times

    Examples:
      | setting                 | environment | own | direct |
      | without a proxy setting | 1           | 0   | 0      |
      | with proxy "inherit"    | 1           | 0   | 0      |
      | with proxy "none"       | 0           | 0   | 1      |
      | with a proxy of its own | 0           | 1   | 0      |

  Scenario Outline: Grok refresh, model discovery, chat and streaming follow the provider proxy
    Given the environment names a proxy for every request
    And a "grok" provider "grok" <setting>
    When "grok" refreshes its CLI login, lists models, chats and streams
    Then every answer comes back
    And the environment's proxy carried <environment> requests
    And the own proxy of "grok" carried <own> requests
    And the provider's servers were reached directly <direct> times

    Examples:
      | setting                 | environment | own | direct |
      | without a proxy setting | 4           | 0   | 0      |
      | with proxy "inherit"    | 4           | 0   | 0      |
      | with proxy "none"       | 0           | 0   | 4      |
      | with a proxy of its own | 0           | 4   | 0      |

  Scenario Outline: Both decision protocols follow the provider proxy
    Given the environment names a proxy for every request
    And an "openai" provider "judge" <setting>
    When "judge" is asked for both decision protocols
    Then every answer comes back
    And the environment's proxy carried <environment> requests
    And the own proxy of "judge" carried <own> requests
    And the provider's servers were reached directly <direct> times

    Examples:
      | setting                 | environment | own | direct |
      | without a proxy setting | 2           | 0   | 0      |
      | with proxy "inherit"    | 2           | 0   | 0      |
      | with proxy "none"       | 0           | 0   | 2      |
      | with a proxy of its own | 0           | 2   | 0      |
