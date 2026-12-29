Feature: Modern MCP transport
  Coddy discovers a modern server and sends protocol metadata on each request,
  without using the legacy initialization handshake.

  Scenario Outline: Call a tool on a modern Streamable HTTP server
    Given a strict modern MCP server over <transport>
    When Coddy connects and calls its advertised tool
    Then the modern server returns the tool result

    Examples:
      | transport       |
      | HTTP            |
      | HTTP with OAuth |

  Scenario: Call a tool on a modern stdio server
    Given a strict modern MCP server over stdio
    When Coddy connects and calls its advertised tool
    Then the modern server returns the tool result

  Scenario: Fall back to initialize when a server does not implement discovery
    Given a legacy Streamable HTTP server that rejects server/discover with HTTP 404 and JSON-RPC -32601
    When Coddy connects to the legacy server and calls its advertised tool
    Then the legacy server returns the tool result

  Scenario: Keep usable tools when another name would invalidate the model request
    Given an MCP server offering issue.get and 2nd_lookup-v1
    When Coddy loads the tool catalog
    Then only 2nd_lookup-v1 is listed and callable
    And a warning identifies the server, the skipped tool and the name rule
