import { exchangeHelp } from "./exchangeHelp";
import { useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { CatalogChannel } from "./CatalogChannel";

export type ExchangeStatus = {
  productId: number;
  pending: boolean;
  pendingChannels?: string[];
  waitingChannels?: string[];
  errors: { variantId: number; variant: string; channel: string; message: string }[];
};

export function CatalogNotice({
  label,
  error = false,
  children,
}: {
  label: string;
  error?: boolean;
  children: ReactNode;
}) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const pinned = useRef(false);
  const [open, setOpen] = useState(false);

  const show = () => {
    const popup = panel.current;
    if (!popup) return;
    popup.hidden = false;
    popup.showPopover?.();
    setOpen(true);
  };
  const close = () => {
    const popup = panel.current;
    pinned.current = false;
    if (popup) {
      if (popup.hasAttribute("popover")) popup.hidePopover?.();
      popup.hidden = true;
    }
    setOpen(false);
  };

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
    const observer =
      typeof ResizeObserver === "function" ? new ResizeObserver(position) : undefined;
    observer?.observe(popup);
    const dismissOutside = (event: PointerEvent) => {
      if (event.target instanceof Node && !button.parentElement?.contains(event.target)) close();
    };
    const dismissOnEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape") close();
    };
    document.addEventListener("keydown", dismissOnEscape);
    document.addEventListener("pointerdown", dismissOutside);
    window.addEventListener("scroll", position, true);
    window.addEventListener("resize", position);
    return () => {
      observer?.disconnect();
      document.removeEventListener("keydown", dismissOnEscape);
      document.removeEventListener("pointerdown", dismissOutside);
      window.removeEventListener("scroll", position, true);
      window.removeEventListener("resize", position);
    };
  }, [open]);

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
        if (event.key === "Escape" && open) {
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
        data-error={error || undefined}
        aria-label={label}
        aria-expanded={open}
        aria-controls={id}
        onClick={() => {
          if (pinned.current && open) close();
          else {
            pinned.current = true;
            show();
          }
        }}
      >
        <span aria-hidden="true">{error ? "!" : "?"}</span>
      </button>
      <div
        ref={panel}
        hidden={!open}
        popover={typeof HTMLElement.prototype.showPopover === "function" ? "auto" : undefined}
        id={id}
        className={error ? "catalog-notice-detail catalog-error-detail" : "catalog-notice-detail"}
        onToggle={(event) => {
          if (typeof event.currentTarget.showPopover !== "function") return;
          const visible = event.currentTarget.matches(":popover-open");
          setOpen(visible);
          if (!visible) pinned.current = false;
        }}
      >
        {children}
      </div>
    </div>
  );
}

export function CatalogExchangeError({
  name,
  errors,
  onOpen,
}: {
  name: string;
  errors: ExchangeStatus["errors"];
  onOpen?: (variantId: number) => void;
}) {
  const sizes = [...new Map(errors.map((e) => [e.variantId, e.variant])).entries()];
  return (
    <CatalogNotice label={`Ошибка обмена: ${name}`} error>
      <strong>Ошибка обмена</strong>
      <ul>
        {errors.map((error) => (
          <li key={JSON.stringify([error.variantId, error.channel, error.message])}>
            <strong>
              <CatalogChannel channel={error.channel} withName />
              {error.variant && ` · ${error.variant}`}
            </strong>
            <div>{error.message}</div>
            {exchangeHelp(error.message) && (
              <div className="editor-secondary">{exchangeHelp(error.message)}</div>
            )}
          </li>
        ))}
      </ul>
      {onOpen &&
        sizes.map(([id, label]) => (
          <button key={id} type="button" className="catalog-error-open" onClick={() => onOpen(id)}>
            Открыть обмен{sizes.length > 1 ? " · " + (label || id) : ""}
          </button>
        ))}
    </CatalogNotice>
  );
}
