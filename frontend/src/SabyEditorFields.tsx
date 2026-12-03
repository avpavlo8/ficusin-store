import { useEffect, useEffectEvent, useState } from "react";
import { api } from "./adminShared";
import { ChannelReferencePicker } from "./ChannelReferencePicker";
import type {
  ChannelCategory,
  SabyEditorConfig,
  SabyEditorField,
  SabyReadLink,
} from "./catalogEditorChannels";
export function SabyEditorFields({
  value,
  onChange,
  linked,
  barcode,
  productId,
  variantId,
  onMatch,
}: {
  value: SabyEditorConfig;
  onChange: (v: SabyEditorConfig, field: SabyEditorField) => void;
  linked?: Pick<SabyReadLink, "id" | "code" | "name">;
  productId?: number;
  variantId?: number;
  onMatch: (code: string, category?: ChannelCategory, folder?: ChannelCategory) => void;
  barcode?: string;
}) {
  const [refs, setRefs] = useState<{ categories: ChannelCategory[]; folders: ChannelCategory[] }>({
    categories: [],
    folders: [],
  });
  useEffect(() => {
    let active = true;
    api<typeof refs>("/api/v1/admin/catalog-editor/references?channel=saby")
      .then((r) => {
        if (active) setRefs(r);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, []);
  const code = value.existingCode.trim();
  const exactLinked =
    !!linked?.id && !!linked.code && code.toUpperCase() === linked.code.toUpperCase();
  const [lookup, setLookup] = useState({ code: "", message: "" });
  const matched = useEffectEvent(onMatch);
  useEffect(() => {
    if (value.mode !== "link" || code.length < 2 || exactLinked) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const { candidates } = await api<{
          candidates: Array<{
            id: string;
            code: string;
            name: string;
            missing: boolean;
            linkedVariantId?: number;
            linkedProductId?: number;
            mappedVariantId?: number;
            mappedProductId?: number;
            category?: ChannelCategory;
            folder?: ChannelCategory;
            channels?: string[];
          }>;
        }>(`/api/v1/admin/saby/link-candidates?q=${encodeURIComponent(code)}`, {
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        const matches = (candidates || []).filter(
          (row) => !row.missing && row.code.toUpperCase() === code.toUpperCase(),
        );
        const item = matches[0];
        let message = "Код не найден в справочнике СБИС.";
        if (matches.length > 1) message = "Найдено несколько записей с этим кодом.";
        else if (item) {
          if (
            (item.linkedVariantId && item.linkedVariantId !== variantId) ||
            (item.mappedVariantId && item.mappedVariantId !== variantId) ||
            (item.linkedProductId && item.linkedProductId !== productId) ||
            (item.mappedProductId && item.mappedProductId !== productId)
          )
            message = "Код уже связан с другим товаром или вариантом.";
          else if (linked?.id && linked.id !== item.id)
            message = "У этого варианта уже есть другая связь СБИС.";
          else {
            matched(code, item.category, item.folder);
            message = [
              item.name,
              ...(item.channels || []).map(
                (channel) =>
                  ({ wb: "Wildberries", ozon: "Ozon", flowwow: "Flowwow" })[channel] || channel,
              ),
              "Связь применится при сохранении.",
            ]
              .filter(Boolean)
              .join(" · ");
          }
        }
        setLookup({ code, message });
      } catch {
        if (!controller.signal.aborted)
          setLookup({ code, message: "Не удалось проверить код СБИС." });
      }
    }, 300);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [code, exactLinked, linked?.id, productId, variantId, value.mode]);
  return (
    <div className="editor-saby-fields wide">
      <label>
        Код товара в СБИС
        <input
          value={value.mode === "link" ? value.existingCode : ""}
          placeholder="X…"
          onChange={(event) => {
            const existingCode = event.target.value.replace(/^[Ххx]/, "X");
            onChange(
              {
                ...value,
                existingCode,
                mode: existingCode.trim() || linked?.id ? "link" : "create",
              },
              "existingCode",
            );
          }}
          onBlur={() => {
            if (value.mode === "link" && /^\d+$/.test(code) && linked?.code !== code)
              onChange({ ...value, existingCode: `X${code}` }, "existingCode");
          }}
        />
      </label>
      {value.mode === "link" && code.length >= 2 && !exactLinked && (
        <p role="status">{lookup.code === code ? lookup.message : "Проверяем код СБИС…"}</p>
      )}
      {exactLinked && linked?.name && <p role="status">{linked.name}</p>}

      <ChannelReferencePicker
        label="Категория в СБИС"
        channel="saby"
        value={value.category}
        items={refs.categories}
        onChange={(category) => onChange({ ...value, category }, "category")}
      />
      <ChannelReferencePicker
        label="Раздел в СБИС"
        channel="saby"
        value={value.folder}
        items={refs.folders}
        onChange={(folder) => onChange({ ...value, folder }, "folder")}
      />

      <div className="editor-channel-mode" role="group" aria-label="Создание или связь СБИС">
        <button
          type="button"
          className="admin-action"
          aria-pressed={value.mode === "create"}
          onClick={() => onChange({ ...value, mode: "create" }, "mode")}
        >
          Создать в СБИС
        </button>
        <button
          type="button"
          className="admin-action"
          aria-pressed={value.mode === "link"}
          onClick={() => onChange({ ...value, mode: "link" }, "mode")}
        >
          Уже создан в СБИС
        </button>
      </div>
      {barcode && <small className="editor-secondary">Штрихкод: {barcode}</small>}
      {linked?.id && (
        <small className="editor-secondary">
          {linked.code
            ? `Связь СБИС: ${linked.code}`
            : "Связь с СБИС есть. Код товара пока не найден."}
        </small>
      )}
    </div>
  );
}
