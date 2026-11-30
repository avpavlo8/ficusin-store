import { useState } from "react";
import { api } from "./adminShared";

function parsePairs(input: string) {
  const variants = new Set<number>();
  const remoteCards = new Set<number>();
  return input
    .trim()
    .split(/\r?\n/)
    .filter((line) => line.trim())
    .map((line, index) => {
      const [variant, remote, expectedSku, ...extra] = line.trim().split(/[\s,;]+/);
      const variantId = Number(variant);
      const remoteId = Number(remote);
      if (
        extra.length ||
        !Number.isSafeInteger(variantId) ||
        variantId <= 0 ||
        !Number.isSafeInteger(remoteId) ||
        remoteId <= 0
      ) {
        throw new Error(
          `Строка ${index + 1}. Укажите ID варианта сайта, ID карточки Flowwow и, при наличии, артикул сайта.`,
        );
      }
      if (variants.has(variantId) || remoteCards.has(remoteId)) {
        throw new Error(`Строка ${index + 1}. Вариант или карточка уже указаны в списке.`);
      }
      variants.add(variantId);
      remoteCards.add(remoteId);
      return { variantId, remoteId, expectedSku };
    });
}

export function FlowwowAttachBatch({ onComplete }: { onComplete: () => Promise<void> }) {
  const [input, setInput] = useState("");
  const [running, setRunning] = useState(false);
  const [progress, setProgress] = useState({ done: 0, total: 0, linked: 0 });
  const [errors, setErrors] = useState<string[]>([]);
  const attach = async () => {
    let pairs: ReturnType<typeof parsePairs>;
    try {
      pairs = parsePairs(input);
    } catch (error) {
      setErrors([(error as Error).message]);
      return;
    }
    setRunning(true);
    setErrors([]);
    setProgress({ done: 0, total: pairs.length, linked: 0 });
    try {
      for (const pair of pairs) {
        let linked = 0;
        try {
          await api("/api/v1/admin/flowwow/links", {
            method: "POST",
            body: JSON.stringify(pair),
          });
          linked = 1;
        } catch (error) {
          setErrors((current) => [
            ...current,
            `${pair.variantId} → ${pair.remoteId}. ${(error as Error).message}`,
          ]);
        }
        setProgress((current) => ({
          ...current,
          done: current.done + 1,
          linked: current.linked + linked,
        }));
      }
      await onComplete();
    } finally {
      setRunning(false);
    }
  };
  return (
    <details>
      <summary>Связать существующие карточки</summary>
      <div className="admin-form-grid">
        <label>
          ID варианта сайта, ID карточки Flowwow и артикул сайта (необязательно)
          <textarea
            rows={5}
            value={input}
            onChange={(event) => setInput(event.target.value)}
            disabled={running}
          />
        </label>
      </div>
      <button
        className="admin-action"
        type="button"
        disabled={running || !input.trim()}
        onClick={() => void attach()}
      >
        Связать карточки
      </button>
      {progress.total > 0 && (
        <p role="status">
          Проверено {progress.done} из {progress.total} · подтверждено связей {progress.linked}
        </p>
      )}
      {errors.length > 0 && (
        <ul>
          {errors.map((error) => (
            <li key={error}>{error}</li>
          ))}
        </ul>
      )}
    </details>
  );
}
