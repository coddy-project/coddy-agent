Feature: Portable session archives over HTTP
  Scenario: Move a compacted conversation to a different project and continue it
    Given a portable archive source conversation with a completed turn
    When I preview the portable archive export
    Then the portable archive response status is 200
    When I download the portable archive
    Then the portable archive response status is 200
    Given the source home is deleted and a fresh destination server starts
    When I preview the portable archive import
    Then the portable archive response status is 200
    When I import the portable archive twice
    Then both imported conversations have new distinct IDs
    And an imported conversation continues with the scripted provider
