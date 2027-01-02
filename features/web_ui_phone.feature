Feature: Mobile layout on phones and tablets
  Phones and tablets share the mobile layout through 1199 CSS pixels. A
  desktop window uses the same layout when narrowed. Enter in the composer
  follows the input device, not the width of the window: a keyboard sends
  with Enter, while touch-only devices keep Return as a newline.

  Scenario: Enter sends from a keyboard, whatever the width of the window
    Then in a narrow desktop window Enter sends the draft
    And Shift+Enter leaves the newline to the browser
    And Ctrl+Enter inserts a newline at the caret instead of sending

  Scenario: On a touch-only phone Return is a newline and the button sends
    Then on a touch-only phone Return inserts a newline and the Send button sends
    And the on-screen keyboard labels its Enter key send, or enter on a touch-only phone

  Scenario: The composer fits a phone
    Then the selector chips scroll sideways in one strip and never run under Send
    And the phone composer grows to two lines before scrolling
    And the composer card has no chip row and the plate over it is finger-sized
    And the composer text is large enough that iOS Safari does not zoom into it

  Scenario: The top bar and the start screen fit a phone
    Then the brand gives way and the top bar icons never slide over it
    And the start screen never widens the page

  Scenario: A phone keeps the same navigation when opening a chat
    Then the phone keeps Scheduler beside History from the start screen into a chat

  Scenario: Other stacked screens fold Dashboard and Scheduler into More
    Then a phone bar keeps History, the environment and More
    And a relay bar adds the swarm beside the environment
    And the menu lists Dashboard, Scheduler and the other available panels, with sign-out last
    And Dashboard and Scheduler open from More and the scheduler count stays visible there
    And picking a folded item opens it and closes the menu

  Scenario: Reading a chat on a tablet
    Then a tablet uses the phone chat tools and scrolls messages inside the chat
    And every width the stylesheet asks about is an edge of the grid or a threshold it lists
    And a settings tile on a phone spells its whole name

  Scenario: The transcript never widens the page
    Then a tool row named after an MCP tool wraps its label inside the row and moves its target and duration under it together
    And a long link or identifier in an answer breaks instead of widening the page

  Scenario: A tool without a separate target keeps its duration beside its full name
    Then a targetless tool row lays its label and duration out as inline text
    And the targetless MCP row keeps its full name, failure marker and duration

  Scenario: Zoom controls remain compact on a phone
    Then the shared image, canvas and swarm zoom controls stay compact at every viewport
    And the swarm layout buttons keep the zoom button height at every viewport

  Scenario: The running task count fits the phone's live line
    Then on a phone the live line shows a short plural task count and still opens the Tasks panel

  Scenario: The on-screen keyboard opens when the reader asks for it
    Then on a touch-only device opening the start screen or a chat leaves the composer unfocused
    And a narrow desktop window still focuses the composer

  Scenario: The scroll-to-bottom button with the on-screen keyboard open
    Then the composer block and its scroll-to-bottom button rise above an overlaying keyboard
    And the scroll-to-bottom button never moves the chat up

  Scenario: Reading a growing answer with the phone keyboard open
    Then the phone chat follows and jumps to the newest message without scrolling the document

  Scenario: Reading and writing in a phone chat
    Then the phone can hide and restore chat tools while writing
    And the phone remembers the title visibility across chats and reloads
    And the restore arrow stays mounted while the next chat loads

  Scenario: Opening tasks and the terminal from a phone chat
    Then More offers Background tasks without a chat canvas shortcut
    And More opens the terminal in a phone chat even with the title hidden

  Scenario: Choosing a folder in a new chat
    Then a new phone chat offers the folder menu before the workspace loads

  Scenario: Opening a file and returning to the folder on mobile
    Then a phone opening a file uses the compact bar before the transcript arrives
    And on phones and tablets reopening Files shows the tree and keeps remembered tabs
