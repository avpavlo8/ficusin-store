import { useId, useLayoutEffect, useRef, useState } from "react";
import { CatalogChannel } from "./CatalogChannel";

export type ExchangeStatus = {
  productId: number;
  pending: boolean;
  pendingChannels?: string[];
  errors: { variantId: number; variant: string; channel: string; message: string }[];
};

export function CatalogExchangeError({
  name,
  errors,
  onOpen,
}: {
  name: string;
  errors: ExchangeStatus["errors"];
  onOpen?: () => void;
}) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const pinned = useRef(false);
  const [open, setOpen] = useState(false);

  useLayoutEffect(() => {
    if (!open || !trigger.current || !panel.current) return;
    const button = trigger.current;
    const popup = panel.current;
    const position = () => {
      const anchor = button.getBoundingClientRect();
      const bounds = popup.getBoundingClientRect();
      const viewport = document.documentElement;
      const left = Math.min(anchor.left, viewport.clientWidth - bounds.width - 8);
      const above = anchor.top - bounds.height + 1;
      const top =
        anchor.bottom + bounds.height > viewport.clientHeight - 8 && above >= 8
          ? above
          : Math.min(anchor.bottom - 1, viewport.clientHeight - bounds.height - 8);
      popup.style.left = Math.max(8, left) + "px";
      popup.style.top = Math.max(8, top) + "px";
    };
    position();
    const observer = new ResizeObserver(position);
    observer.observe(popup);
    window.addEventListener("scroll", position, true);
    window.addEventListener("resize", position);
    return () => {
      observer.disconnect();
      window.removeEventListener("scroll", position, true);
      window.removeEventListener("resize", position);
    };
  }, [open]);

  const show = () => panel.current?.showPopover();
  const close = () => {
    pinned.current = false;
    panel.current?.hidePopover();
  };
  return (
    <div
      className="catalog-error-notice"
      onPointerEnter={(event) => {
        if (event.pointerType === "mouse") show();
      }}
      onPointerLeave={(event) => {
        if (
          event.pointerType === "mouse" &&
          !pinned.current &&
          !event.currentTarget.contains(document.activeElement)
        )
          close();
      }}
      onFocus={show}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) close();
      }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && panel.current?.matches(":popover-open")) {
          event.preventDefault();
          trigger.current?.focus();
          close();
        }
      }}
    >
      <button
        ref={trigger}
        type="button"
        className="catalog-error-trigger"
        aria-label={`Ошибка обмена: ${name}`}
        aria-expanded={open}
        aria-controls={id}
        onClick={() => {
          if (pinned.current && panel.current?.matches(":popover-open")) close();
          else {
            pinned.current = true;
            show();
          }
        }}
      >
        <span aria-hidden="true">!</span>
      </button>
      <div
        ref={panel}
        popover="auto"
        id={id}
        className="catalog-error-detail"
        onToggle={(event) => {
          const visible = event.currentTarget.matches(":popover-open");
          setOpen(visible);
          if (!visible) pinned.current = false;
        }}
      >
        <strong>Ошибка обмена</strong>
        <ul>
          {errors.map((error) => (
            <li key={JSON.stringify([error.variantId, error.channel, error.message])}>
              <strong>
                <CatalogChannel channel={error.channel} withName />
                {error.variant && ` · ${error.variant}`}
              </strong>
              <div>{error.message}</div>
            </li>
          ))}
        </ul>
        {onOpen && (
          <button type="button" className="catalog-error-open" onClick={onOpen}>
            Открыть обмен
          </button>
        )}
      </div>
    </div>
  );
}
