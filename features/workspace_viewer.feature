Feature: Preview a session workspace through the HTTP surface
  The Files window reads the session's own workspace, including files larger than
  the old text preview limit. Native media uses a scoped URL without API headers.

  Scenario: Browse one directory without walking the whole workspace
    Given a file viewer server with a workspace
    And a workspace file "notes/readme.md" containing "# Notes\n"
    When I browse the directory "notes"
    Then the directory lists the file "readme.md"

  Scenario: A directory lists its folders before its files
    Given a file viewer server with a workspace
    And a workspace file "notes/a-readme.md" containing "# Notes\n"
    And a workspace file "notes/drafts/idea.md" containing "idea"
    And a workspace file "notes/Archive/old.md" containing "old"
    When I browse the directory "notes"
    Then the directory lists "Archive, drafts, a-readme.md" in that order

  Scenario: Read a line window beyond 512 KiB
    Given a file viewer server with a workspace
    And a large workspace text file
    When I read the large file from line offset 99998
    Then the next line offset is 99999 and more lines remain

  Scenario: Stream a range using a scoped URL
    Given a file viewer server with a workspace
    And a workspace file "clip.txt" containing "hello world"
    When I mint a media URL for "clip.txt" using API authentication
    And I read the first five bytes using only that URL
    Then the response is a partial range containing "hello"

  Scenario: Edit a text file through a pinned snapshot
    Given a file viewer server with a workspace
    And a workspace file "notes/readme.md" containing "# Notes\n"
    When I read the file "notes/readme.md" whole for editing
    And I save the file "notes/readme.md" as "# Notes\n\nChanged\n" using that snapshot
    Then the workspace file "notes/readme.md" contains "# Notes\n\nChanged\n"

  Scenario: Ask which paths an answer names are files of the workspace
    Given a file viewer server with a workspace
    And a workspace file "notes/readme.md" containing "# Notes\n"
    When I ask which of "notes/readme.md, notes, missing.go" are in the workspace
    Then "notes/readme.md" is a file, "notes" is a directory and "missing.go" is not there

  Scenario: Create, rename and delete workspace entries
    Given a file viewer server with a workspace
    When I create a workspace directory "drafts"
    And I create a workspace file "drafts/note.txt"
    And I rename workspace file "drafts/note.txt" to "final.txt"
    Then the workspace file "drafts/final.txt" contains ""
    When I delete workspace file "drafts/final.txt"
    And I delete workspace directory "drafts"
    Then the workspace entry "drafts" is absent
