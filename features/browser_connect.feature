Feature: The browser extension's WebSocket endpoint
  Scenario: A plain HTTP request gets a response even when it accepts gzip
    Given the browser endpoint is enabled with an extension key
    When an extension sends a GET to /browser/v1/connect accepting gzip without a WebSocket upgrade
    Then the server answers HTTP 400 Bad Request

  Scenario: Safari opens the extension socket
    Given the browser endpoint is enabled with an extension key
    When a Safari web extension requests a WebSocket upgrade
    Then the server switches to WebSocket
