import { useT } from "../i18n/I18nProvider";

/**
 * Takes the reader to either end of the transcript (first or newest message).
 * Both buttons live in the composer's column (`.chat-bottom-inner`) rather than
 * against the viewport, so they ride with the composer on every shell: see
 * DESIGN.md, Transcript scroll-to-bottom button.
 *
 * Each button stays mounted for the whole chat and crosses between its two
 * states with a transition, because an unmounted node cannot animate its way
 * out.
 */
export function TranscriptScrollButton(props: {
  direction: "top" | "bottom";
  visible: boolean;
  onClick: () => void;
}) {
  const { t } = useT();
  const isTop = props.direction === "top";
  const label = t(isTop ? "chat.scrollToTop" : "chat.scrollToBottom");
  const className = [
    "chat-scroll-bottom",
    isTop ? "chat-scroll-top" : "",
    props.visible ? "is-visible" : "",
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <button
      type="button"
      className={className}
      data-testid={isTop ? "chat-scroll-top" : "chat-scroll-bottom"}
      data-visible={props.visible ? "true" : "false"}
      aria-label={label}
      aria-hidden={props.visible ? undefined : true}
      inert={!props.visible}
      tabIndex={props.visible ? undefined : -1}
      title={label}
      onClick={(e) => {
        // The button may be about to hide; focus must not stay behind on it.
        e.currentTarget.blur();
        props.onClick();
      }}
    >
      <svg
        width="16"
        height="16"
        viewBox="0 0 16 16"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
        aria-hidden
      >
        <path
          d="M8 3v9m0 0 4-4m-4 4-4-4"
          stroke="currentColor"
          strokeWidth="1.6"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    </button>
  );
}
