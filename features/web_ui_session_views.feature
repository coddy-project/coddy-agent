Feature: The views of a chat
  A chat has four views beside the conversation: files, the terminal, background
  tasks and edits. The folder above the composer opens Files. Only a chat
  without that control needs a Files button in the header. Tasks open in the dock beside the
  chat, without a tab strip; the files open in a window over the chat, the way
  the documentation does, with the workspace tree on the left and the files
  opened from it as tabs on the right, each with nothing over it (what the
  window draws for each kind of file is web_ui_files_formats.feature). Over the composer of a running chat a plate joined to the top of
  the composer card names the repository, the branch - its tooltip naming the
  worktree in a linked one - and, at its right edge and only while git reports
  uncommitted changes in the chat's folder, git's count of them in a light
  frame, which opens the edits window, every diff in one document. The edits
  window is framed and headed the way the Files window is: the tree switch and
  the title on the left, a menu, the expand button and the close button on the
  right, and on the left a tree of the changed files - only those - whose rows
  scroll the diffs to their file.

  Scenario: The header shows the views as buttons
    Then the folder opens Files without a duplicate button in the desktop header
    And a header without a folder shortcut offers Files alongside Tasks
    And the count of the edits is there only while git reports changes
    And a button opens its view
    And the button of the view on show is pressed

  Scenario: The background tasks open in the dock, the edits in a window of their own
    Then the edits open in their window, and the address names them
    And the background tasks open in the dock with no tab strip

  Scenario: The plate over the composer names where a running chat works
    Then a running chat names its repository, branch and changes over the composer
    And a linked worktree is named in the tooltip of its branch
    And a linked worktree's plate has no exit button and still opens the edits
    And before the chat starts the folder, branch and worktree are picks on the plate
    And the start screen opens on the folder and the worktree choice remembered in this browser
    And the start screen shows the branch the folder is on now

  Scenario: The folder stays usable while workspace details load
    Then switching chats keeps the new folder available before its workspace context arrives
    And a new chat offers the folder picker before its workspace context arrives

  Scenario: Starting another chat after working in a linked worktree
    Then a new chat restores the main checkout instead of a remembered worktree

  Scenario: The edits window is framed and headed like the Files window
    Then the edits window is headed like the Files window
    And the menu of the edits holds side by side, collapse all and discard all
    And the tree of the edits lists only the changed files
    And a file picked in the tree of the edits is scrolled to and marked
    And the code of every row of a diff starts at one edge, whatever its line numbers
    And a click beside the edits window puts it away

  Scenario: Uncommitted changes are discarded from the edits, after a question
    Then discarding a file asks first, then puts it back through the server
    And discarding everything asks first, and a refusal touches nothing

  Scenario: A file offers GitHub-style review and preview controls
    When a file header offers rich preview, Viewed and whole-file context controls
    Then file actions keep discard and delete behind a menu
    And a binary file shows the old and new byte sizes
    And an image reports its width and height after loading
    And expanded contiguous hunks have no blank separator
    And a large diff waits for the reader to ask for it
    And the Viewed counter shows progress and turns complete when every file is viewed

  Scenario: The terminal opens in a window of its own
    Then the terminal opens in a window of its own and closes by its own control
    And the terminal stays open while the files and the tasks come and go
    And on the stacked shell the terminal is the whole screen and cannot be dragged
    And on a desktop the window is placed, dragged by its head and remembered
    And a desktop window goes full screen and back, and is still full screen next time

  Scenario: Return to the current canvas without asking the agent
    Then the canvas command opens the current board without sending a message

  Scenario: The files open in a window over the chat
    Then the files open in a window over the chat, not in the dock
    And the window shows the workspace tree beside an empty preview
    And the names in the tree start where the filter's text does
    And a file picked in the tree opens in a tab, and a second one beside it
    And the same file placeholder stays visible until editable text is ready
    And a text file opens in edit mode, and Read only shows its source until cleared
    And the filter searches the whole workspace
    And a files address opens the window on its file
    And Ctrl+Shift+F opens the files window and closes it
