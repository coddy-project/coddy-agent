Feature: Private reports from the web UI
  Scenario: Find the privacy policy in Coddy
    Then the policy opens safely in the browser or in the mobile app

  Scenario: Report a completed assistant response
    Then an explicit report sends only a category by default and shows a receipt
    And a mobile report can include a manually edited excerpt
