Feature: Code highlighting follows the UI theme
  Assistant code blocks use the declared language and the active theme palette.

  Scenario: Every registered built-in theme provides a complete syntax palette
    Then the built-in themes supply all syntax colors
    And code token styles use the theme palette

  Scenario: Switching to an extension theme loads its syntax palette
    Then a manifest theme switches the accent and syntax palette together
