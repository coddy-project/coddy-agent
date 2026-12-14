Feature: The web UI tells the model what it draws
  The web UI draws Mermaid and SVG fences as pictures and typesets LaTeX. A
  turn sent from it tells the model to use diagrams and formulas where useful.
  Other clients of the same API keep the plain prompt. An HTTP wake rebuilds
  the block from the last HTTP agent turn's profile.
  When the operator enables Worktree, the turn also says that branch work
  belongs in a dedicated worktree rather than the main checkout.

  Scenario: A turn from the web UI carries the web UI's block
    Given a Coddy HTTP server with a recording agent
    When the web UI sends "draw the request path" to /v1/responses
    Then the turn's system prompt includes "## Answering in the Coddy web UI"
    And the block names mermaid fences and LaTeX formulas
    And the block keeps each display math delimiter alone on its own line
    And the rendered block is cleared after the turn

  Scenario: The worktree checkbox tells the agent where branch work belongs
    Given a Coddy HTTP server with a recording agent
    And the session runs in a Git repository
    When the web UI sends "implement the request" with worktree enabled to /v1/responses
    Then the admitted turn requests worktree guidance
    And the rendered block is cleared after the turn
