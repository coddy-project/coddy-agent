//go:build http && ui

package ui

import (
	"testing"

	"github.com/cucumber/godog"
)

func TestWebUIPhoneFeature(t *testing.T) {
	const phoneChat = "src/ui/chat/phoneChatTitle.test.tsx"
	const composer = "src/ui/chat/Composer.test.tsx"
	const layout = "src/ui/phoneLayoutCss.test.ts"
	const nav = "src/ui/nav/NavRail.test.tsx"
	const grid = "src/ui/layoutGridCss.test.ts"
	const wrap = "src/ui/messages/transcriptWrapCss.test.ts"
	const toolRow = "src/ui/messages/ToolCallMessage.test.tsx"
	suite := godog.TestSuite{
		Name: "web_ui_phone",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^the phone keeps Scheduler beside History from the start screen into a chat$`, func() error {
				return runVitestScenario(phoneChat, "the phone keeps Scheduler beside History from the start screen into a chat")
			})
			sc.Step(`^the phone remembers the title visibility across chats and reloads$`, func() error {
				return runVitestScenario(phoneChat, "the phone remembers the title visibility across chats and reloads")
			})
			sc.Step(`^the phone composer grows to two lines before scrolling$`, func() error {
				return runVitestScenario("src/ui/chat/ComposerHeight.test.tsx", "the phone composer grows to two lines before scrolling")
			})
			sc.Step(`^a phone opening a file uses the compact bar before the transcript arrives$`, func() error {
				return runVitestScenario(phoneChat, "a phone opening a file uses the compact bar before the transcript arrives")
			})
			sc.Step(`^on phones and tablets reopening Files shows the tree and keeps remembered tabs$`, func() error {
				const file = "src/ui/files/FilesView.test.tsx"
				if err := runVitestScenario(file, "at 390px reopening Files shows the tree and keeps remembered tabs"); err != nil {
					return err
				}
				return runVitestScenario(file, "at 820px reopening Files shows the tree and keeps remembered tabs")
			})
			sc.Step(`^a new phone chat offers the folder menu before the workspace loads$`, func() error {
				return runVitestScenario(phoneChat, "a new phone chat offers the folder menu before the workspace loads")
			})
			sc.Step(`^the phone can hide and restore chat tools while writing$`, func() error {
				return runVitestScenario(phoneChat, "the phone can hide and restore chat tools while writing")
			})
			sc.Step(`^More offers Background tasks without a chat canvas shortcut$`, func() error {
				return runVitestScenario(phoneChat, "More offers Background tasks without a chat canvas shortcut")
			})
			sc.Step(`^More opens the terminal in a phone chat even with the title hidden$`, func() error {
				return runVitestScenario(phoneChat, "More opens the terminal in a phone chat even with the title hidden")
			})
			sc.Step(`^the restore arrow stays mounted while the next chat loads$`, func() error {
				return runVitestScenario(phoneChat, "the restore arrow stays mounted while the next chat loads")
			})
			sc.Step(`^on a phone the live line shows a short plural task count and still opens the Tasks panel$`, func() error {
				return runVitestScenario("src/ui/messages/TurnTasksSegment.phone.test.tsx", "phone task counts live uses a compact count and keeps the panel action")
			})
			sc.Step(`^in a narrow desktop window Enter sends the draft$`, func() error {
				return runVitestScenario(composer, "a narrow desktop window: Enter sends")
			})
			sc.Step(`^Shift\+Enter leaves the newline to the browser$`, func() error {
				return runVitestScenario(composer, "Shift+Enter leaves the newline to the browser and does not send")
			})
			sc.Step(`^Ctrl\+Enter inserts a newline at the caret instead of sending$`, func() error {
				return runVitestScenario(composer, "Ctrl+Enter inserts a newline at the caret and does not send")
			})
			sc.Step(`^on a touch-only phone Return inserts a newline and the Send button sends$`, func() error {
				return runVitestScenario(composer, "a touch-only phone: Return inserts a newline and the Send button sends")
			})
			sc.Step(`^the on-screen keyboard labels its Enter key send, or enter on a touch-only phone$`, func() error {
				return runVitestScenario(composer, "the keyboard's Enter key is labelled send, or enter on a touch-only phone")
			})
			sc.Step(`^the selector chips scroll sideways in one strip and never run under Send$`, func() error {
				if err := runVitestScenario(layout, "phone composer the selector chips are one sideways-scrolling strip beside the send button"); err != nil {
					return err
				}
				return runVitestScenario(layout, "phone composer the send button and the context ring never shrink")
			})
			sc.Step(`^the composer card has no chip row and the plate over it is finger-sized$`, func() error {
				if err := runVitestScenario(composer, "the improve-prompt button stands in the field's corner and the card has no chip row"); err != nil {
					return err
				}
				if err := runVitestScenario(layout, "phone composer the composer has no chip row left to scroll"); err != nil {
					return err
				}
				return runVitestScenario(layout, "phone composer the plate's picks and git's count are finger-sized on a touch screen or a phone")
			})
			sc.Step(`^the composer text is large enough that iOS Safari does not zoom into it$`, func() error {
				return runVitestScenario(layout, "text fields do not make iOS Safari zoom the composer and its highlight mirror are 16px together")
			})
			sc.Step(`^on a touch-only device opening the start screen or a chat leaves the composer unfocused$`, func() error {
				return runVitestScenario(composer, "a touch-only device keeps the keyboard closed on the start screen and in a chat")
			})
			sc.Step(`^a narrow desktop window still focuses the composer$`, func() error {
				return runVitestScenario(composer, "a narrow desktop window still focuses the field: it has a keyboard")
			})
			sc.Step(`^the composer block and its scroll-to-bottom button rise above an overlaying keyboard$`, func() error {
				return runVitestScenario("src/ui/chat/ChatScreen.test.tsx", "on the stacked shell the composer block rises above an overlaying keyboard")
			})
			sc.Step(`^the phone chat follows and jumps to the newest message without scrolling the document$`, func() error {
				return runVitestScenario("src/ui/chat/ChatScreen.test.tsx", "nonempty phone chat follows and jumps on #messages, not the document")
			})
			sc.Step(`^the scroll-to-bottom button never moves the chat up$`, func() error {
				return runVitestScenario("src/ui/chat/ChatScreen.test.tsx", "the scroll-to-bottom button never moves the transcript up")
			})
			sc.Step(`^the brand gives way and the top bar icons never slide over it$`, func() error {
				return runVitestScenario(layout, "phone top bar the brand is what gives way: it may shrink and clips, the icons never slide over it")
			})
			sc.Step(`^a phone bar keeps History, the environment and More$`, func() error {
				return runVitestScenario(nav, "NavRail on a phone: the More menu keeps history and the environment in the bar, the rest behind More")
			})
			sc.Step(`^a relay bar adds the swarm beside the environment$`, func() error {
				return runVitestScenario(nav, "NavRail on a phone: the More menu adds the swarm to the bar on a relay, beside the environment")
			})
			sc.Step(`^the menu lists Dashboard, Scheduler and the other available panels, with sign-out last$`, func() error {
				return runVitestScenario(nav, "NavRail on a phone: the More menu holds the installation's surfaces, sign-out last under a separator")
			})
			sc.Step(`^Dashboard and Scheduler open from More and the scheduler count stays visible there$`, func() error {
				for _, name := range []string{
					"folds dashboard into More, closes on selection and reflects its active state",
					"folds scheduler into More, closes on selection and reflects its active state",
					"keeps the scheduler's active count on its menu item",
				} {
					if err := runVitestScenario(nav, "NavRail on a phone: the More menu "+name); err != nil {
						return err
					}
				}
				return nil
			})
			sc.Step(`^picking a folded item opens it and closes the menu$`, func() error {
				return runVitestScenario(nav, "NavRail on a phone: the More menu picking a folded item opens it and closes the menu")
			})
			sc.Step(`^the start screen never widens the page$`, func() error {
				return runVitestScenario(layout, "the start screen never widens the page the hero column is a track that cannot grow past its container")
			})
			sc.Step(`^a tablet uses the phone chat tools and scrolls messages inside the chat$`, func() error {
				return runVitestScenario(phoneChat, "a tablet uses the phone chat tools and scrolls messages inside the chat")
			})
			sc.Step(`^every width the stylesheet asks about is an edge of the grid or a threshold it lists$`, func() error {
				for _, name := range []string{
					"the layout grid every width query of the stylesheet is a tier edge or a listed component threshold",
					"the layout grid DESIGN.md names every tier edge the stylesheet uses, and every threshold it lists is in use",
					"the layout grid the code asks for a width only through shellBreakpoint.ts",
				} {
					if err := runVitestScenario(grid, name); err != nil {
						return err
					}
				}
				return nil
			})
			sc.Step(`^a settings tile on a phone spells its whole name$`, func() error {
				return runVitestScenario(layout, "phone settings a section tile spells its whole name: the title wraps to two lines instead of an ellipsis")
			})
			sc.Step(`^a tool row named after an MCP tool wraps its label inside the row and moves its target and duration under it together$`, func() error {
				for _, name := range []string{
					"a tool row never widens the transcript the label keeps its line while it fits, and wraps inside the row when it does not",
					"a tool row never widens the transcript the head wraps, so what trails a full-width label moves under it",
					"a tool row never widens the transcript what trails the label moves as one group, and only when the label's line lacks the room it needs",
				} {
					if err := runVitestScenario(wrap, name); err != nil {
						return err
					}
				}
				return runVitestScenario(toolRow, "the target, the failure marker and the duration trail the label as one group")
			})
			sc.Step(`^a targetless tool row lays its label and duration out as inline text$`, func() error {
				return runVitestScenario(wrap, "a tool row never widens the transcript a targetless head lays its label and duration out as inline text")
			})
			sc.Step(`^the targetless MCP row keeps its full name, failure marker and duration$`, func() error {
				return runVitestScenario(toolRow, "targetless mcp__playwright__browser_run_code_unsafe uses inline flow")
			})
			sc.Step(`^the shared image, canvas and swarm zoom controls stay compact at every viewport$`, func() error {
				return runVitestScenario("src/ui/docs/docsReaderCss.test.ts", "shared zoom controls stay compact at every viewport")
			})
			sc.Step(`^the swarm layout buttons keep the zoom button height at every viewport$`, func() error {
				return runVitestScenario("src/ui/swarm/swarmGraphCss.test.ts", "swarm graph canvas sizing layout buttons keep the zoom button height at every viewport")
			})
			sc.Step(`^a long link or identifier in an answer breaks instead of widening the page$`, func() error {
				if err := runVitestScenario(wrap, "an answer never widens the transcript a long link or word in the prose breaks where it has to"); err != nil {
					return err
				}
				return runVitestScenario(wrap, "an answer never widens the transcript inline code is at most a line wide and wraps inside its chip")
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/web_ui_phone.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("web UI phone feature failed")
	}
}
