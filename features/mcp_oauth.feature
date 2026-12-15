Feature: Sign in to a remote MCP server
  Scenario: A public client signs in once and a later session calls a tool
    Given a remote MCP server with a registered OAuth client in mcp.json
    When I authorize the challenged scope in my browser with PKCE and a verified issuer
    Then a new MCP pool can call its protected tool without another sign-in
