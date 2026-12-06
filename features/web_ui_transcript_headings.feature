Feature: Navigate chat messages by heading
  Screen reader users can find prompts and replies by heading.
  Markdown headings keep their original levels.

  @ui
  Scenario: Prompts and replies start with localized message headings
    Then prompts and replies start with localized level-six headings, keep their article names and preserve Markdown heading levels
