Feature: Project skills in a workspace group
  Scenario: Select a project skill without changing the primary catalog
    Given two workspace projects with different check skills
    When the model loads the check skill from api
    Then the model receives only the api skill and the project catalog identifies its owner
