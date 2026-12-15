Feature: Find a conversation by words from different turns
  Scenario: History and a relay find the same conversation without returning its messages
    Given a conversation about deployment, an archived copy and a partial match
    Then the saved search text includes the late reply
    When I search History for "МИГРАЦ откат postgres"
    Then only "sess_work" is listed without message text
    When I search the swarm for "postgres откат миграц"
    Then only "sess_work" is listed without message text
    When I search the archive for "postgres откат миграц"
    Then only "sess_old" is listed without message text
