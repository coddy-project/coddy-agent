Feature: An ordinary fold uses the accepted projection of the history
  Scenario: A tool result after the accepted request changes which old reads are stale
    Given a Responses turn has accepted a request containing an old file read
    When a later tool result modifies that file before the ordinary fold
    Then the fold sends the original accepted prefix before its instruction
