Feature: Home paths in filesystem tools
  A leading tilde in a filesystem tool path names the current user's home, the
  same way it does in an @ mention. The model can therefore write and read
  ~/notes.md without creating a literal "~" directory under the workspace.

  Scenario: Write and read a file under the current user's home
    Given a workspace separate from the home directory
    When I write "~/notes.md" with the filesystem tool:
      """
      remember this
      """
    Then the home file "notes.md" holds the content:
      """
      remember this
      """
    And the workspace has no literal "~" entry
    When I read "~/notes.md" with the filesystem tool
    Then the read output is:
      """
      remember this
      """
