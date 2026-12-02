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
  productId,
  variantId,
  onMatch,
}: {
  value: SabyEditorConfig;
  onChange: (v: SabyEditorConfig, field: SabyEditorField) => void;
  productId?: number;
  variantId?: number;
  onMatch: (code: string, category?: ChannelCategory, folder?: ChannelCategory) => void;
  linked?: Pick<SabyReadLink, "id" | "code">;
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
  const [lookup, setLookup] = useState({ code: "", message: "" });
  const matched = useEffectEvent(onMatch);
  useEffect(() => {
    if (code.length < 2 || code === linked?.code) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const { candidates } = await api<{
          candidates: {
            code: string;
            name: string;
            missing: boolean;
            linkedVariantId?: number;
            linkedProductId?: number;
            mappedProductId?: number;
            category?: ChannelCategory;
            folder?: ChannelCategory;
            channels?: string[];
          }[];
        }>("/api/v1/admin/saby/link-candidates?q=" + encodeURIComponent(code), {
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        const matches = candidates.filter(
          (item) => !item.missing && item.code.toLowerCase() === code.toLowerCase(),
        );
        const item = matches[0];
        let message = "Код не найден в справочнике СБИС.";
        if (matches.length > 1) message = "Найдено несколько записей с этим кодом.";
        else if (item) {
          if (
            (item.linkedVariantId && item.linkedVariantId !== variantId) ||
            (item.linkedProductId && item.linkedProductId !== productId) ||
            (item.mappedProductId && item.mappedProductId !== productId)
          )
            message = "Код уже связан с другим товаром или вариантом.";
          else {
            matched(code, item.category, item.folder);
            const names: Record<string, string> = {
              wb: "Wildberries",
              ozon: "Ozon",
              flowwow: "Flowwow",
            };
            message = [
              item.name,
              ...(item.channels || []).map((c) => names[c] || c),
              "Связь применится при сохранении.",
            ].join(" · ");
          }
        }
        setLookup({ code, message });
      } catch {
        if (!controller.signal.aborted)
          setLookup({ code, message: "Не удалось проверить код СБИС." });
      }
    }, 350);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [code, linked?.code, variantId, productId]);
  return (
    <div className="editor-saby-fields">
      <label>
        Код товара в СБИС
        <input
          value={value.existingCode}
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
            const code = value.existingCode.trim();
            if (!code && linked?.code) {
              onChange({ ...value, existingCode: linked.code, mode: "link" }, "existingCode");
            } else if (/^\d+$/.test(code) && code !== linked?.code) {
              onChange({ ...value, existingCode: `X${code}`, mode: "link" }, "existingCode");
            }
          }}
        />
      </label>
      {code.length >= 2 && code !== linked?.code && (
        <p role="status">{lookup.code === code ? lookup.message : "Проверяем код СБИС…"}</p>
      )}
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
    </div>
  );
}
