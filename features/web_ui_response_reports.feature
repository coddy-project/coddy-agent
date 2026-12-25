Feature: Report a bug from Settings
  Scenario: Find the privacy policy in Coddy
    Then the policy opens safely in the browser or in the mobile app

  Scenario: Report a bug from Settings on the web
    Then the confirmation opens a blank public GitHub issue

  Scenario: Report a bug from Settings on mobile
    Then the confirmation uses the native mobile destination

  Scenario: Find the report button in Settings
    Then the bug button sits immediately before the privacy policy

  Scenario: Read a conversation without report controls
    Then assistant messages reserve no space for a report button
