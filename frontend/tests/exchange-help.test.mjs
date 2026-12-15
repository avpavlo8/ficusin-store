import test from "node:test";
import assert from "node:assert/strict";
import {
  exchangeDelay,
  exchangeHelp,
  retryExplanation,
  waitingStock,
} from "../src/exchangeHelp.ts";

test("ожидание остатка не скрывает работу остальных каналов", () => {
  const w = {
    channel: "flowwow",
    status: "queued",
    message: "Ожидаем поступления или свежего остатка СБИС для обновления Flowwow",
  };
  assert.equal(exchangeDelay([w]), 60000);
  assert.equal(exchangeDelay([w, { ...w, channel: "wb" }]), 3000);
  assert.equal(waitingStock({ ...w, status: "failed" }), false);
  assert.equal(exchangeDelay([{ ...w, status: "failed" }]), 0);
});
test("сообщение менеджеру отделено от сетевой диагностики", () => {
  assert.match(retryExplanation({ status: 400, message: "HTTP 400 POST /api" }), /привязку/);
  assert.equal(
    retryExplanation({ status: 400, userMessage: "Выберите размер" }),
    "Выберите размер",
  );
  assert.match(exchangeHelp("Ошибка обмена фото HTTP 423"), /Менять товар не нужно/);
  assert.match(exchangeHelp("Не подтверждена характеристика №4191"), /О растении/);
  assert.match(exchangeHelp("В карточке 8 фото, ожидалось 10"), /обложку/);
  assert.match(exchangeHelp("Цена. Связь WB изменилась"), /артикул и ID/);
  assert.equal(exchangeHelp("Проверено"), "");
});
