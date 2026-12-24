Feature: Report an assistant response in GitHub Issues
  Scenario: Find the privacy policy in Coddy
    Then the policy opens safely in the browser or in the mobile app

  Scenario: Report a completed assistant response on the web
    Then the confirmation opens a blank public GitHub issue

  Scenario: Report a completed assistant response on mobile
    Then the confirmation uses the native mobile destination

  Scenario: An assistant update leads into a tool call
    Then the report slot sits beside the update instead of adding a blank line
