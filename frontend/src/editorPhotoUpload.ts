import { api } from "./adminShared";
import { readDraftMedia, type DraftMedia } from "./productCreationDraft";

export async function stageEditorPhoto(productId: number, item: DraftMedia) {
  const blob = await readDraftMedia(item.id);
  if (!blob) throw new Error(`Добавьте файл «${item.name}» ещё раз.`);
  if (!item.type.startsWith("image/"))
    throw new Error("Для публикации доступны только изображения.");
  let image = blob;
  if (!["image/jpeg", "image/png", "image/gif"].includes(blob.type)) {
    const bitmap = await createImageBitmap(blob);
    try {
      const canvas = document.createElement("canvas");
      canvas.width = bitmap.width;
      canvas.height = bitmap.height;
      const context = canvas.getContext("2d");
      if (!context) throw new Error("Не удалось подготовить фотографию.");
      context.fillStyle = "#fff";
      context.fillRect(0, 0, canvas.width, canvas.height);
      context.drawImage(bitmap, 0, 0);
      image = await new Promise<Blob>((resolve, reject) =>
        canvas.toBlob(
          (result) =>
            result ? resolve(result) : reject(new Error("Не удалось подготовить фотографию.")),
          "image/jpeg",
          0.92,
        ),
      );
    } finally {
      bitmap.close();
    }
  }
  const form = new FormData();
  form.append("file", image, item.name);
  const result = await api<{ token: string; url?: string }>(
    `/api/v1/admin/products/${productId}/editor-uploads`,
    { method: "POST", body: form, signal: AbortSignal.timeout(120000) },
  );
  if (!result.token)
    throw new Error("Сервер не подтвердил подготовку фотографии. Нажмите «Сохранить» ещё раз.");
  return result;
}
