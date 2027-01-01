Feature: Portable project archives over HTTP
  Scenario: Move a whole project with its chats to a clean destination
    Given a portable project fixture with files chats archived and binary content
    When I preview the portable project export
    Then the portable project archive response status is 200
    And the portable project export preview reports the project contents
    When I download the portable project archive
    Then the portable project archive response status is 200
    And the portable project download is a project zip
    Given the portable project source is gone and a fresh destination server starts
    When I preview the portable project import
    Then the portable project archive response status is 200
    And the portable project import preview reports the project contents
    When I import the portable project archive
    Then the portable project archive response status is 201
    And the restored project preserves files chats and binary content

  Scenario: Export only editable project sources
    Given a portable project fixture with files chats archived and binary content
    When I preview the portable project source export
    Then the portable project archive response status is 200
    When I download the portable project source archive
    Then the portable project archive response status is 200
    And the source archive contains only project files
