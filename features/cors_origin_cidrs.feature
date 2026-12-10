Feature: CORS may admit IP origins from a configured network
  Scenario: A browser on the local subnet can call the remote API from any port
    Given a coddy HTTP server with token "remote-secret" whose CORS allowlist includes CIDR "192.168.1.0/24"
    When a page at "http://192.168.1.73:49152" sends a preflight for GET "/v1/models"
    Then the preflight is answered with 204
    And the response allows the origin "http://192.168.1.73:49152"
