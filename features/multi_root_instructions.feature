Feature: Instructions for named projects in a workspace group

  Scenario: Project instructions reach the model at startup or with the path that needs them
    Given a workspace group with startup and on-demand project instructions
    When the model reads the startup project's source and the on-demand project's source
    And the user mentions another folder of the on-demand project
    Then the first model request names the projects and carries their startup instructions and qualified always-on rules
    And on-demand instructions and scoped rules travel once with the tool result or user message that activated them
    And project labels and dependencies use the actual folder names
    And every model request retains the original system message and appends to the cached prefix
