Feature: An answer whose text and reasoning interleave is shown once
  Scenario: A model sends more reasoning inside a word
    Then reasoning that resumes mid-word keeps one answer and one token count

  Scenario: A tool separates two parts of an ACP answer
    Then a tool between answer parts preserves both segment ids
    And a turn whose merged answer carries the id of its first segment counts as answered
