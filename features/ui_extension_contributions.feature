Feature: UI extension contributions
  Scenario: Listen to navigation and completed work
    Given extension listeners for navigation steps and turns
    When the user changes tabs and a model step and turn finish
    Then the extension receives the completed events with their context

  Scenario: Render an MCP call with extension code
    Given an extension renderer for a named MCP tool
    When the tool input and result change
    Then the custom card updates and original details remain available

  Scenario: Add a field to an existing settings section
    Given an extension field in the Agent settings section
    When the user edits its value
    Then the field updates the extension namespace in the configuration draft

  Scenario: Draw a stream frame the host has no row for
    Given an extension message renderer matching one frame event
    When a live turn stream carries a frame of that event
    Then the renderer draws one ext_frame row in the transcript

  Scenario: Decorate the permission card of a waiting tool call
    Given an extension permission preview for a named tool
    When a call of that tool waits for permission
    Then the preview appears under the host call preview and the host options remain

  Scenario: Extend the session dashboard without modifying the host DOM
    Given an extension that subscribes to the dashboard toolbar
    When the dashboard opens and closes
    Then the extension receives the toolbar and then null
    And it can rename the dashboard refresh interval by its schema key

  Scenario: Open a panel from a menu item
    Given an extension panel and a menu action that opens it
    When the user selects the menu action
    Then the panel opens with the extension content

  Scenario: Repaint the app with a theme override
    Given an extension that overrides theme colours
    When the override replaces the accent colour
    Then the app repaints live and removing the override restores the theme

  Scenario: Hide session rows with an extension filter
    Given an extension session filter that hides archived rows
    When the History listing holds archived and active sessions
    Then the listing shows only the rows every extension filter passes

  Scenario: Watch the browser window lifecycle
    Given an extension watching focus and unloading
    When the window focus changes and unloading starts
    Then the extension receives focus and beforeunload events

  Scenario: Read parsed chat activity and generation progress
    Given a running chat with an answer and a generation rate
    When the extension reads the chat status
    Then it receives the activity and parsed progress fields

  Scenario: Mount beside the composer model and send controls
    Given a composer with model and send controls
    When the extension asks for the fine composer anchors
    Then the card, model and send anchor boxes are available

  Scenario: Read the saved provider catalog without credentials
    Given a configured provider with credentials and advertised models
    When the extension lists providers and their models
    Then provider rows omit credentials and model rows are normalized

  Scenario: Keep the extension theme-token contract stable
    Given an extension that injects a private token
    When it reads the versioned token contract
    Then the host token shape stays fixed and unknown overrides are refused

  Scenario: Stream a browser response and use a lifetime-bound WebSocket
    Given a streaming browser response and a WebSocket endpoint
    When the extension reads chunks and its lifetime ends
    Then chunks arrive incrementally and the socket closes

  Scenario: Install extension styles before the first app render
    Given an enabled extension with a stylesheet
    When the initial extension load starts
    Then the stylesheet is installed before the app mounts, without waiting for activation

  Scenario: Alter host and extension composer controls together
    Given host and extension controls in the composer
    When an alter pass retitles, reorders and hides entries by namespaced key
    Then the mixed control list follows the pass and conditional controls stay live

  Scenario: Refuse an unsupported extension before importing code
    Given a package requiring a feature the host does not offer
    When its compatibility is checked
    Then Settings names the missing feature and the module is not read

  Scenario: Place one control and rename one row without moving the rest
    Given host composer controls and Appearance rows
    When an extension places a control after host/model and renames the language row
    Then unrelated controls keep their order and only the language title changes

  Scenario: Invoke a slot owner without reading its DOM
    Given an OK, coddy panel and its addon
    When the addon invokes the tricks hook with disco
    Then the panel performs the trick through its own handler

  Scenario: Upsert a provider and its model by name
    Given a provider and model that need onboarding
    When the extension upserts them by name in one call
    Then provider and model are installed in one configuration transaction

  Scenario: Alter schema Settings rows and their search entries together
    Given nested schema-driven Settings rows and row alter passes
    When a pass hides, retitles and reorders rows
    Then drawing and search agree and configuration values stay untouched

  Scenario: Select and revoke a theme supplied by an extension manifest
    Given an enabled package with a manifest theme and its CSS
    When the operator selects the theme and the package disappears
    Then the dynamic theme applies and the app falls back to the built-in dark theme

  Scenario: Show NeuralDeep uptime in its provider row
    Given a special block matching neuraldeep and an uptime API answer
    When the provider row mounts the block
    Then it renders current status and daily history through the server proxy

  Scenario: Alter hand-drawn Settings blocks and extension blocks together
    Given Appearance landmarks and a provider-row extension block
    When alter passes hide, retitle and reorder special rows
    Then drawing and search agree and provider metadata stays sanitized
