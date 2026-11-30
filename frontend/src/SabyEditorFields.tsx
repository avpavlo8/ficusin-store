import { useEffect, useState } from "react";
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
}: {
  value: SabyEditorConfig;
  onChange: (v: SabyEditorConfig, field: SabyEditorField) => void;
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
