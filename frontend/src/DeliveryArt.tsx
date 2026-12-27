type DeliveryArtProps = {
  kind: "pickup" | "cdek" | "yandex";
  selected: boolean;
  animationId: number;
};

export function DeliveryArt({ kind, selected, animationId }: DeliveryArtProps) {
  if (kind === "yandex")
    return (
      <span className="checkout-delivery-art" aria-hidden="true">
        <svg
          width="86"
          height="56"
          viewBox="0 0 100 64"
          fill="none"
          stroke="#283e33"
          strokeWidth="2.5"
          strokeLinejoin="round"
          strokeLinecap="round"
        >
          <path d="M8 48h84" opacity=".3" />
          <path fill="#ffcf43" d="M14 43v-9l7-3 10-14h30l14 13 12 3 3 11H14z" />
          <path fill="#fffdf3" d="M26 30l7-10h12v10zm23 0V20h11l11 10z" />
          <path d="M46 31v12M8 23h10M4 29h9" />
          <circle cx="30" cy="44" r="7" fill="#fff" />
          <circle cx="74" cy="44" r="7" fill="#fff" />
        </svg>
      </span>
    );
  const isShop = kind === "pickup";
  const playing = selected && animationId > 0;
  return (
    <span
      className={`checkout-delivery-art ${selected ? "is-selected" : ""}`}
      data-kind={kind}
      aria-hidden="true"
    >
      <span className="delivery-art-frame">
        <img
          key={`image-${animationId}`}
          className={
            isShop ? "delivery-shop-image" : `delivery-van-image ${playing ? "is-driving" : ""}`
          }
          src={
            isShop
              ? "/assets/redesign/checkout-pickup-shop-v1.png"
              : "/assets/redesign/checkout-cdek-vehicle-v1.png"
          }
          alt=""
          width="640"
          height="427"
          draggable={false}
        />
        {isShop && (
          <span
            key={`entrance-${animationId}`}
            className={`delivery-shop-entrance ${playing ? "is-opening" : ""}`}
          >
            <span className="delivery-shop-door door-left" />
            <span className="delivery-shop-door door-right" />
          </span>
        )}
      </span>
    </span>
  );
}
