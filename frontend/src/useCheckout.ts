import { useExpress } from "./useExpress";
import { sumMoney, addMoney, toKopecks } from "./lib/money";
import type { Dispatch, FormEvent, SetStateAction } from "react";
import { useEffect, useMemo, useState } from "react";
import type { CartLine } from "./CartCheckout";
import { normalizeRussianPhone } from "./lib/phone";
import { discountedPrice } from "./lib/checkoutPrice";
import { getOrderAttribution, track } from "./lib/analytics";

type Cart = Record<string, number>;
export type CheckoutProfile = {
  name: string;
  phone: string;
  email: string;
  address: string;
};
type PaymentMethod = { id: string; title: string; note: string };
export type CdekCity = { code: number; city: string; region?: string };
export type CdekOffice = {
  code: string;
  name: string;
  location: { city: string; address: string; address_full?: string };
  work_time?: string;
};
export type CdekQuote = {
  tariffCode: number;
  tariffName: string;
  price: number;
  daysMin: number;
  daysMax: number;
};
export type CdekMode = "pvz" | "courier";
type CdekResult = { key: string; offices: CdekOffice[]; quotes: CdekQuote[]; error: string };
const baseDeliveryOptions = [
  { id: "pickup", title: "Самовывоз в Рязани", detail: "Бесплатно", fee: 0 },
  { id: "yandex", title: "Яндекс Доставка по Рязани", detail: "Сегодня до двери", fee: null },
  { id: "cdek", title: "СДЭК по России", detail: "Рассчитаем по адресу", fee: null },
] as const;

type UseCheckoutArgs = {
  cartLines: CartLine[];
  cartCount: number;
  setCart: Dispatch<SetStateAction<Cart>>;
  setNotice: Dispatch<SetStateAction<string>>;
  discountBps: number;
};

export function useCheckout({
  cartLines,
  cartCount,
  setCart,
  setNotice,
  discountBps: personalBps,
}: UseCheckoutArgs) {
  const express = useExpress(cartLines);
  const [delivery, setDelivery] = useState("pickup");
  const [submitting, setSubmitting] = useState(false);
  const [orderNumber, setOrderNumber] = useState("");
  const [orderConfirmationReason, setOrderConfirmationReason] = useState<
    "preorder" | "delivery" | "manager" | null
  >(null);
  const orderConfirmationPending = orderConfirmationReason !== null;
  const [cdekCityQuery, setCdekCityQuery] = useState("");
  const [cdekCities, setCdekCities] = useState<CdekCity[]>([]);
  const [cdekCity, setCdekCity] = useState<CdekCity | null>(null);
  const [cdekMode, setCdekMode] = useState<CdekMode>("pvz");
  const [courierAddress, setCourierAddress] = useState("");
  const [courierUnit, setCourierUnit] = useState("");
  const [cdekResult, setCdekResult] = useState<CdekResult | null>(null);
  const [cdekOfficeCode, setCdekOfficeCode] = useState("");
  const [cdekOfficeQuery, setCdekOfficeQuery] = useState("");
  const [cdekOfficeListOpen, setCdekOfficeListOpen] = useState(false);
  const [cdekTariffCode, setCdekTariffCode] = useState(0);
  const [paymentOptions, setPaymentOptions] = useState<{
    delivery: string;
    methods: PaymentMethod[];
  }>({ delivery: "", methods: [] });
  const paymentMethods = paymentOptions.delivery === delivery ? paymentOptions.methods : [];
  const [paymentMethod, setPaymentMethod] = useState("online");
  const [cityLoading, setCityLoading] = useState(false);
  const [cityError, setCityError] = useState("");
  const [cdekAvailable, setCdekAvailable] = useState(true);
  const [cdekCourierAvailable, setCdekCourierAvailable] = useState(false);
  const [checkoutProfile, setCheckoutProfile] = useState<CheckoutProfile>({
    name: "",
    phone: "",
    email: "",
    address: "",
  });

  useEffect(() => {
    let cancelled = false;
    fetch(`/api/v1/payments/methods?delivery=${encodeURIComponent(delivery)}`, {
      credentials: "same-origin",
      cache: "no-store",
    })
      .then((response) => response.json())
      .then((data: { methods?: PaymentMethod[] }) => {
        if (cancelled) return;
        const methods = (data.methods ?? []).filter(
          (m) => delivery !== "yandex" || m.id === "online",
        );
        setPaymentOptions({ delivery, methods });
        setPaymentMethod((current) =>
          methods.some((item) => item.id === current) ? current : (methods[0]?.id ?? "online"),
        );
      })
      .catch(() => {
        if (!cancelled) setPaymentOptions({ delivery, methods: [] });
      });
    return () => {
      cancelled = true;
    };
  }, [delivery]);

  useEffect(() => {
    fetch("/api/v1/delivery/cdek?action=status", { cache: "no-store" })
      .then((response) => response.json())
      .then((data: { available?: boolean; courierAvailable?: boolean }) => {
        setCdekAvailable(Boolean(data.available));
        setCdekCourierAvailable(data.courierAvailable === true);
      })
      .catch(() => setCdekAvailable(false));
  }, []);

  useEffect(() => {
    if (
      delivery !== "cdek" ||
      cdekCityQuery.trim().length < 2 ||
      cdekCityQuery.trim() === cdekCity?.city
    ) {
      return;
    }
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        setCityLoading(true);
        setCityError("");
        const response = await fetch(
          `/api/v1/delivery/cdek?action=cities&city=${encodeURIComponent(cdekCityQuery.trim())}`,
          { signal: controller.signal },
        );
        const data = (await response.json()) as { cities?: CdekCity[]; error?: string };
        if (!response.ok) throw new Error(data.error || "Не удалось найти город");
        if (!controller.signal.aborted) setCdekCities(data.cities ?? []);
      } catch (error) {
        if ((error as Error).name !== "AbortError") {
          setCityError(error instanceof Error ? error.message : "Не удалось найти город");
        }
      } finally {
        if (!controller.signal.aborted) setCityLoading(false);
      }
    }, 350);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [delivery, cdekCityQuery, cdekCity]);

  const [gift, setGift] = useState({ code: "", pin: "", balance: 0 });
  const usingGift = delivery === "pickup" && paymentMethod === "gift";
  const [promoCode, setPromoCode] = useState("");
  const [promoPercent, setPromoPercent] = useState(0);
  const [promoError, setPromoError] = useState("");
  const [checking, setChecking] = useState(false);
  const promoApplied =
    promoPercent * 100 > personalBps &&
    cartLines.some(
      (item) =>
        !item.id.startsWith("discount:") &&
        discountedPrice(item.price, promoPercent * 100) < discountedPrice(item.price, personalBps),
    );
  const discountBps = promoApplied ? promoPercent * 100 : personalBps;
  const quoteRequest =
    delivery === "cdek" && cdekCity
      ? JSON.stringify({
          ...(promoApplied && { promoCode }),
          cityCode: cdekCity.code,
          mode: cdekMode,
          items: cartLines.map(({ id, quantity }) => ({ id, quantity })),
        })
      : "";
  const cityCode = cdekCity?.code;
  useEffect(() => {
    if (!quoteRequest || !cityCode) return;
    const controller = new AbortController();
    const { signal } = controller;

    async function loadOffices(): Promise<CdekOffice[]> {
      if (cdekMode === "courier") return [];
      const response = await fetch(`/api/v1/delivery/cdek?action=offices&cityCode=${cityCode}`, {
        signal,
      });
      const data = (await response.json()) as { offices?: CdekOffice[]; error?: string };
      if (!response.ok) throw new Error(data.error || "Не удалось загрузить пункты выдачи");
      if (!data.offices?.length) throw new Error("В этом городе нет доступных пунктов выдачи");
      return data.offices;
    }

    async function loadQuotes(): Promise<CdekQuote[]> {
      const response = await fetch("/api/v1/delivery/cdek", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: quoteRequest,
        signal,
      });
      if (!response.ok) return [];
      const data = (await response.json()) as { quotes?: CdekQuote[] };
      return data.quotes ?? [];
    }

    void Promise.allSettled([loadOffices(), loadQuotes()]).then(([offices, quotes]) => {
      if (signal.aborted) return;
      setCdekResult({
        key: quoteRequest,
        offices: offices.status === "fulfilled" ? offices.value : [],
        quotes: quotes.status === "fulfilled" ? quotes.value : [],
        error: offices.status === "rejected" ? (offices.reason as Error).message : "",
      });
    });
    return () => controller.abort();
  }, [quoteRequest, cityCode, cdekMode]);

  const result = cdekResult?.key === quoteRequest ? cdekResult : null;
  const cdekLoading = (cityLoading && !cdekCity) || (!!quoteRequest && !result);
  const cdekError = cdekCity ? (result?.error ?? "") : cityError;
  const cdekOffices = result?.offices ?? [];
  const cdekQuotes = result?.quotes ?? [];
  const deliveryOptions = useMemo(
    () =>
      baseDeliveryOptions.filter((item) =>
        item.id === "yandex" ? express.enabled : item.id !== "cdek" || cdekAvailable,
      ),
    [cdekAvailable, express.enabled],
  );
  const promo = {
    text: promoCode,
    applied: promoApplied,
    checking,
    error:
      promoError ||
      (promoPercent && !promoApplied
        ? promoPercent * 100 <= personalBps
          ? "Ваша персональная скидка не меньше. Код не потрачен."
          : "Промокод не действует на товары в корзине."
        : ""),
    change(value: string) {
      if (!/^[0-9]{0,5}$/.test(value)) return;
      setPromoCode(value);
      setPromoPercent(0);
      setPromoError("");
      setNotice("");
    },
    async apply() {
      if (promoCode.length !== 5 || checking) return;
      setChecking(true);
      setPromoError("");
      setNotice("");
      try {
        const response = await fetch("/api/v1/promo-codes/check", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ code: promoCode }),
        });
        const data = await response.json();
        if (!response.ok || !data.percent) setPromoError(data.error || "Проверьте промокод");
        else {
          setPromoPercent(data.percent);
        }
      } catch {
        setPromoError("Не удалось проверить код. Попробуйте ещё раз.");
      } finally {
        setChecking(false);
      }
    },
  };
  const originalSubtotal = sumMoney(cartLines);
  const subtotal = sumMoney(
    cartLines.map((item) => ({
      price: item.id.startsWith("discount:")
        ? item.price
        : discountedPrice(item.price, discountBps),
      quantity: item.quantity,
    })),
  );
  const discountAmount = addMoney(originalSubtotal, -subtotal);
  const hasPreorder = cartLines.some(
    (item) => item.stock !== undefined && item.stock < item.quantity,
  );
  const availableDelivery = deliveryOptions.filter((o) => o.id !== "yandex" || !hasPreorder);
  const deliveryOption = deliveryOptions.find((item) => item.id === delivery) ?? deliveryOptions[0];
  const cdekQuote =
    cdekQuotes.find((item) => item.tariffCode === cdekTariffCode) ?? cdekQuotes[0] ?? null;
  const cdekFeePending = delivery === "cdek" && !cdekQuote;
  const deliveryFeePending = cdekFeePending;
  const deliveryFee =
    delivery === "yandex"
      ? (express.quote?.feeKopecks ?? 0) / 100
      : delivery === "cdek"
        ? cdekFeePending
          ? 0
          : (cdekQuote?.price ?? 0)
        : (deliveryOption?.fee ?? 0);
  const officeSearch = cdekOfficeQuery.trim().toLowerCase();
  const cdekOfficeMatches = (
    officeSearch
      ? cdekOffices.filter((office) =>
          `${office.location.address} ${office.name}`.toLowerCase().includes(officeSearch),
        )
      : cdekOffices
  ).slice(0, 12);
  const selectedOffice = cdekOffices.find((office) => office.code === cdekOfficeCode) ?? null;
  const total = addMoney(subtotal, deliveryFee);

  function changeCdekCity(query: string) {
    setCdekCityQuery(query);
    setCdekCity(null);
    setCdekCities([]);
    setCdekResult(null);
    setCdekOfficeCode("");
    setCdekOfficeQuery("");
    setCdekOfficeListOpen(false);
    setCdekTariffCode(0);
    setCourierAddress("");
    setCourierUnit("");
    setCityLoading(false);
    setCityError("");
  }

  function chooseCdekCity(city: CdekCity) {
    changeCdekCity(city.city);
    setCdekCity(city);
  }

  function changeCdekMode(mode: CdekMode) {
    setCdekMode(mode);
    setCdekTariffCode(0);
    setCdekOfficeListOpen(false);
  }

  async function submitOrder(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setNotice("");
    if (usingGift && !gift.balance) return;
    if (checking || (promoCode && !promoApplied)) return;
    setSubmitting(true);
    const form = new FormData(event.currentTarget);
    const phoneInput = event.currentTarget.elements.namedItem("phone") as HTMLInputElement;
    const phone = normalizeRussianPhone(String(form.get("phone") ?? ""));
    if (!phone) {
      phoneInput.setCustomValidity(
        "Введите российский номер: 9151234567, 79151234567 или 89151234567",
      );
      phoneInput.reportValidity();
      setSubmitting(false);
      return;
    }
    phoneInput.setCustomValidity("");
    phoneInput.value = phone;
    const address = courierAddress.trim();
    const unit = courierUnit.trim();
    const fullCourierAddress = unit
      ? `${address}, ${/^\d/.test(unit) ? "кв. " : ""}${unit}`
      : address;
    const payload = {
      ...(usingGift && {
        gift: {
          code: gift.code,
          pin: gift.pin,
          expectedMinor: Math.min(toKopecks(total), gift.balance),
        },
      }),
      ...(promoApplied && { promoCode }),
      customer: {
        name: String(form.get("name") ?? ""),
        phone,
        email: String(form.get("email") ?? ""),
        address: String(form.get("address") ?? ""),
        comment: String(form.get("comment") ?? ""),
      },
      delivery,
      express: delivery === "yandex" ? { quote: express.quote, unit: express.unit } : undefined,
      cdek:
        delivery === "cdek"
          ? {
              cityCode: cdekCity?.code,
              cityName: cdekCity?.city,
              mode: cdekMode,
              ...(cdekMode === "courier"
                ? { courierAddress: fullCourierAddress }
                : { officeCode: cdekOfficeCode }),
              tariffCode: cdekQuote?.tariffCode ?? 0,
            }
          : undefined,
      items: cartLines.map((item) => ({
        id: item.id,
        quantity: item.quantity,
        ...(item.id.startsWith("discount:") && { expectedUnitPriceMinor: toKopecks(item.price) }),
      })),
      consent: form.get("consent") === "on",
      offerAccepted: form.get("offerAccepted") === "on",
      paymentMethod: usingGift
        ? "on_delivery"
        : hasPreorder && delivery !== "pickup"
          ? ""
          : paymentMethods.some((option) => option.id === paymentMethod)
            ? paymentMethod
            : "",
      attribution: getOrderAttribution(),
    };

    const needsManagerConfirmation = cartLines.some(
      (item) =>
        item.available === false || (item.stock !== undefined && item.stock < item.quantity),
    );
    try {
      const response = await fetch("/api/v1/orders", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const data = (await response.json()) as {
        orderNumber?: string;
        guestPaymentToken?: string;
        paymentStatus?: string;
        hasPreorder?: boolean;
        deliveryFeePending?: boolean;
        error?: string;
      };
      if (!response.ok || !data.orderNumber) {
        throw new Error(data.error || "Не удалось оформить заказ");
      }
      track("add_shipping_info", {
        value: subtotal,
        quantity: cartCount,
        properties: { delivery, ...(delivery === "cdek" ? { cdekMode } : {}) },
      });
      if (!hasPreorder)
        track("add_payment_info", {
          value: subtotal,
          quantity: cartCount,
          properties: { paymentMethod },
        });
      const deliveryRequiresConfirmation = deliveryFeePending || data.deliveryFeePending === true;
      setOrderConfirmationReason(
        needsManagerConfirmation || data.hasPreorder === true
          ? "preorder"
          : deliveryRequiresConfirmation
            ? "delivery"
            : data.paymentStatus === "manager_confirmation"
              ? "manager"
              : null,
      );
      setOrderNumber(data.orderNumber);
      setGift({ code: "", pin: "", balance: 0 });
      setPromoCode("");
      setPromoPercent(0);
      setCart({});
      window.scrollTo({ top: 0, behavior: "auto" });
      if (
        !hasPreorder &&
        paymentMethod === "online" &&
        data.paymentStatus === "pending" &&
        !data.hasPreorder &&
        !deliveryRequiresConfirmation
      ) {
        try {
          const payment = await fetch(
            `/api/v1/payments/orders/${encodeURIComponent(data.orderNumber)}`,
            {
              method: "POST",
              headers: data.guestPaymentToken
                ? { "X-Order-Payment-Token": data.guestPaymentToken }
                : {},
              credentials: "same-origin",
            },
          );
          const result = (await payment.json()) as { confirmationUrl?: string; error?: string };
          if (!payment.ok) throw new Error(result.error || "Не удалось начать оплату");
          if (result.confirmationUrl) {
            track("payment_redirect", {
              value: subtotal,
              quantity: cartCount,
            });
            window.location.assign(result.confirmationUrl);
            return;
          }
        } catch {
          setNotice("Заказ оформлен. Оплатить можно из личного кабинета");
        }
      }
    } catch (error) {
      track("checkout_error", {
        value: total,
        quantity: cartCount,
        properties: {
          delivery,
          paymentMethod,
        },
      });
      setNotice(error instanceof Error ? error.message : "Не удалось оформить заказ");
    } finally {
      setSubmitting(false);
    }
  }

  return {
    setCheckoutProfile,
    panelProps: {
      gift,
      setGift,
      promo,
      cartLines,
      orderNumber,
      orderConfirmationPending,
      orderConfirmationReason,
      submitOrder,
      checkoutProfile,
      setCheckoutProfile,
      express,
      availableDelivery,
      delivery,
      setDelivery,
      cdekQuote,
      cdekCity,
      cdekCityQuery,
      changeCdekCity,
      cdekMode,
      cdekCourierAvailable,
      changeCdekMode,
      courierAddress,
      setCourierAddress,
      courierUnit,
      setCourierUnit,
      cdekOfficeCode,
      setCdekOfficeCode,
      cdekOfficeQuery,
      setCdekOfficeQuery,
      setCdekTariffCode,
      cdekCities,
      chooseCdekCity,
      cdekLoading,
      cdekError,
      cdekOffices,
      setCdekOfficeListOpen,
      cdekOfficeListOpen,
      cdekOfficeMatches,
      selectedOffice,
      cdekFeePending,
      cartCount,
      hasPreorder,
      cdekQuotes,
      paymentMethods,
      paymentMethod,
      setPaymentMethod,
      subtotal,
      originalSubtotal,
      discountAmount,
      discountBps,
      deliveryFee,
      total,
      submitting,
      deliveryFeePending,
    },
  };
}
