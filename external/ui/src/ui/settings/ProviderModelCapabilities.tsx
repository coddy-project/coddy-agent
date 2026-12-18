import { useContext, useLayoutEffect, useRef, useState } from "react";
import { PaneHidden, PanePortal } from "../components/PanePortal";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { useT } from "../i18n/I18nProvider";
import {
  modelConfigFromListing,
  providerModelSupportsText,
  type FetchedModel,
} from "./useProviderModels";

const shapes = {
  decisions: "M6 2h4v4H6zM8 6v2.5m-4.5 2V8.5h9v2M2 10.5h3v3H2zM11 10.5h3v3h-3z",
  image: "M2 3h12v10H2zM2 11l3.5-3.5L9 11l2-2 3 3M10.5 6h.01",
  text: "M2.5 4h11m-11 4h11m-11 4h7",
} as const;

function CapabilityIcon(props: { label: string; kind: keyof typeof shapes }) {
  const trigger = useRef<HTMLSpanElement>(null);
  const tooltip = useRef<HTMLSpanElement>(null);
  const hovered = useRef(false);
  const [open, setOpen] = useState(false);
  const hidden = useContext(PaneHidden);
  useEscapeCloses(open, () => setOpen(false));

  useLayoutEffect(() => {
    if (!open || hidden || !trigger.current || !tooltip.current) return;
    const { left, width, top, bottom } =
      trigger.current.getBoundingClientRect();
    const tip = tooltip.current;
    const margin = 12;
    const gap = 8;
    const centered = left + (width - tip.offsetWidth) / 2;
    const rightEdge = window.innerWidth - margin - tip.offsetWidth;
    const above = top - gap - tip.offsetHeight;
    const below = Math.min(
      bottom + gap,
      window.innerHeight - margin - tip.offsetHeight,
    );
    tip.style.left = `${Math.max(margin, Math.min(centered, rightEdge))}px`;
    tip.style.top = `${Math.max(margin, above >= margin ? above : below)}px`;
    const close = () => setOpen(false);
    document.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      document.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [open, hidden, props.label]);

  return (
    <>
      <span
        ref={trigger}
        className="provider-models-capability"
        role="img"
        aria-label={props.label}
        tabIndex={0}
        title=""
        onFocus={() => setOpen(true)}
        onBlur={() => {
          if (!hovered.current) setOpen(false);
        }}
        onMouseEnter={() => {
          hovered.current = true;
          setOpen(true);
        }}
        onMouseLeave={(event) => {
          hovered.current = false;
          if (event.currentTarget !== document.activeElement) setOpen(false);
        }}
      >
        <svg
          width="14"
          height="14"
          viewBox="0 0 16 16"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.3"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
          focusable="false"
        >
          <path d={shapes[props.kind]} />
        </svg>
      </span>
      {open ? (
        <PanePortal>
          <span ref={tooltip} role="tooltip" className="field-hint-tip">
            {props.label}
          </span>
        </PanePortal>
      ) : null}
    </>
  );
}

export function ProviderModelCapabilities(props: {
  model: FetchedModel;
  showDecisions: boolean;
}) {
  const { t } = useT();
  const { model, showDecisions } = props;
  const { multimodal, image_generation: imageOutput } =
    modelConfigFromListing(model);
  const decisions = showDecisions ? model.decisions : undefined;
  const hasDecisions = decisions?.enable || decisions?.only;
  const text = providerModelSupportsText(model);
  if (!hasDecisions && !text && !multimodal && !imageOutput) return null;

  const protocol = decisions?.api
    ? ` · ${t(`settings.decisions.protocol.${decisions.api}`)}`
    : "";
  return (
    <span className="provider-models-capabilities">
      {hasDecisions ? (
        <CapabilityIcon
          kind="decisions"
          label={`${t(decisions?.only ? "settings.modelIcons.decisionsOnly" : "settings.modelIcons.decisions")}${protocol}`}
        />
      ) : null}
      {multimodal || imageOutput ? (
        <CapabilityIcon
          kind="image"
          label={t(
            multimodal
              ? imageOutput
                ? "settings.modelIcons.imageBoth"
                : "settings.modelIcons.imageInput"
              : "settings.modelIcons.imageOutput",
          )}
        />
      ) : null}
      {text ? (
        <CapabilityIcon kind="text" label={t("settings.modelIcons.text")} />
      ) : null}
    </span>
  );
}
