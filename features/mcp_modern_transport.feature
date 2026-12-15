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
