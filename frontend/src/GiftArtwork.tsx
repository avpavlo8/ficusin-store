import { useEffect, useRef, useState } from "react";
import { QRCodeCanvas } from "qrcode.react";
import { formatMoney } from "./lib/money";

type Artwork = {
  recipient: string;
  sender: string;
  greeting: string;
  face: number;
  saby: string;
  pin?: string;
  paidCopy?: boolean;
};

// Embed a single high-resolution JPEG on an A6 landscape page. Use byte offsets
// (including the binary image), so the output needs no fonts or remote resources.
function giftPDF(canvas: HTMLCanvasElement) {
  const image = Uint8Array.from(atob(canvas.toDataURL("image/jpeg", 0.97).split(",")[1]), (c) =>
    c.charCodeAt(0),
  );
  const encoder = new TextEncoder();
  const chunks: BlobPart[] = [];
  const offsets: number[] = [];
  let pos = 0;
  function add(s: string) {
    const bytes = encoder.encode(s);
    chunks.push(bytes);
    pos += bytes.length;
  }
  function obj(body: string) {
    offsets.push(pos);
    add(`${offsets.length} 0 obj\n${body}\nendobj\n`);
  }
  add("%PDF-1.4\n");
  obj("<< /Type /Catalog /Pages 2 0 R >>");
  obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>");
  obj(
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 420 298] /Resources << /XObject << /Card 5 0 R >> >> /Contents 4 0 R >>",
  );
  const stream = "q 420 0 0 298 0 0 cm /Card Do Q\n";
  obj(`<< /Length ${stream.length} >>\nstream\n${stream}endstream`);
  offsets.push(pos);
  add(
    `5 0 obj\n<< /Type /XObject /Subtype /Image /Width ${canvas.width} /Height ${canvas.height} /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${image.length} >>\nstream\n`,
  );
  chunks.push(image);
  pos += image.length;
  add("\nendstream\nendobj\n");
  const xref = pos;
  add("xref\n0 6\n0000000000 65535 f \n");
  offsets.forEach((n) => add(String(n).padStart(10, "0") + " 00000 n \n"));
  add(`trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`);
  return new Blob(chunks, { type: "application/pdf" });
}
function paint(
  c: CanvasRenderingContext2D,
  g: Artwork,
  logo: HTMLImageElement,
  qr: HTMLCanvasElement,
) {
  const ink = "#183f32",
    ivory = "#fbf6e8";
  c.fillStyle = ivory;
  c.fillRect(0, 0, 1680, 1192);
  c.fillStyle = ink;
  c.fillRect(0, 0, 1680, 810);
  c.strokeStyle = "#bdcb97";
  c.lineWidth = 2;
  c.strokeRect(32, 32, 1616, 746);
  c.drawImage(logo, 90, 73, 338, 105);
  function text(
    s: string,
    x: number,
    y: number,
    size: number,
    width: number,
    color = ivory,
    font = "Arial",
  ) {
    c.fillStyle = color;
    c.font = `${size}px ${font}`;
    c.fillText(s, x, y, width);
  }
  // Ficus branch, two-tone leaves and vein details.
  c.save();
  c.translate(1320, 825);
  c.rotate(0.16);
  c.lineWidth = 7;
  c.strokeStyle = "#baac72";
  c.beginPath();
  c.moveTo(0, 0);
  c.lineTo(0, -666);
  c.stroke();
  for (let i = 0; i < 7; i++) {
    c.save();
    c.translate(0, -85 - i * 87);
    c.rotate(i === 6 ? 0.27 : (i % 2 === 0 ? -1 : 1) * (1.26 - 0.084 * i));
    const h = 325 - 13 * i,
      w = h * 0.4;
    for (const sign of [-1, 1]) {
      c.beginPath();
      c.moveTo(0, 0);
      c.bezierCurveTo(sign * w, -h * 0.23, sign * w * 0.68, -h * 0.73, 0, -h);
      c.closePath();
      c.fillStyle =
        sign === 1
          ? ["#69926c", "#afbc71", "#588565"][i % 3]
          : ["#50795c", "#879f59", "#38674b"][i % 3];
      c.fill();
      c.lineWidth = 1.6;
      c.strokeStyle = "#e1d59499";
      for (let j = 1; j <= 6; j++) {
        const y = -h * j * 0.112;
        c.beginPath();
        c.moveTo(0, y);
        c.quadraticCurveTo(sign * w * 0.28, y - 16, sign * w * 0.43, y - 52);
        c.stroke();
      }
    }
    c.beginPath();
    c.moveTo(0, 0);
    c.lineTo(0, -h);
    c.stroke();
    c.restore();
  }
  c.restore();
  text("ПОДАРОЧНЫЙ СЕРТИФИКАТ", 92, 270, 39, 910, "#e3cf99");
  text(formatMoney(g.face / 100), 83, 450, 184, 860, ivory, "Georgia");
  text(g.recipient, 90, 548, 62, 915, ivory, "Georgia");
  const words = g.greeting.trim().split(/\s+/);
  let line = "",
    row = 0;
  c.font = "34px Arial";
  for (const word of words) {
    if (row < 2 && line && c.measureText(line + " " + word).width > 855) {
      text(line, 92, 610 + row * 42, 34, 885);
      row++;
      line = "";
    }
    line += (line ? " " : "") + word;
  }
  text(line, 92, 610 + row * 42, 34, 885);
  if (g.sender) text("От " + g.sender, 92, 749, 32, 890, "#e3cf99");
  c.fillStyle = ivory;
  c.fillRect(0, 810, 1680, 382);
  text("Номер сертификата", 92, 894, 30, 620, ink);
  text(g.saby || "•••", 90, 984, 78, 620, ink);
  if (!g.paidCopy) {
    text("PIN для проверки", 775, 894, 30, 440, ink);
    text(g.pin || "••••••••", 775, 976, 54, 420, ink);
  }
  text("Бессрочно  ·  Можно тратить частями  ·  ficusin.ru", 92, 1060, 36, 1135, ink);
  text("В магазине и при самовывозе. Покажите сертификат кассиру.", 92, 1120, 32, 1160, ink);
  if (g.pin || g.paidCopy) c.drawImage(qr, 1300, 853, 290, 290);
  else text("ОБРАЗЕЦ", 1300, 975, 44, 295, ink);
}
export default function GiftArtwork(g: Artwork) {
  const card = useRef<HTMLCanvasElement>(null),
    qr = useRef<HTMLCanvasElement>(null);
  const [ready, setReady] = useState(""),
    [failed, setFailed] = useState(false);
  const key = JSON.stringify(g);
  const canPrint = Boolean(g.pin || (g.paidCopy && g.saby && g.face > 0));
  useEffect(() => {
    let current = true;
    const logo = new Image();
    logo.src = "/assets/brand/graphite-v1/wordmark-ivory.svg";
    logo
      .decode()
      .then(() => {
        if (!current || !card.current || !qr.current) return;
        paint(card.current.getContext("2d")!, JSON.parse(key), logo, qr.current);
        setReady(key);
      })
      .catch(() => {
        if (current) setFailed(true);
      });
    return () => {
      current = false;
    };
  }, [key]);
  function save(pdf: boolean) {
    const el = card.current;
    if (!el || ready !== key || !canPrint) return;
    const link = document.createElement("a");
    link.download = "ficusin-" + g.saby + (pdf ? ".pdf" : ".png");
    link.href = pdf ? URL.createObjectURL(giftPDF(el)) : el.toDataURL("image/png");
    link.click();
    if (pdf) setTimeout(() => URL.revokeObjectURL(link.href), 30000);
  }
  return (
    <div className="gift-art">
      <QRCodeCanvas
        ref={qr}
        value={g.saby || "preview"}
        marginSize={4}
        size={290}
        level="M"
        style={{ display: "none" }}
      />
      <canvas ref={card} width={1680} height={1192} aria-label="Макет подарочного сертификата" />
      {failed && <p role="alert">Не удалось загрузить логотип. Повторите попытку.</p>}
      {canPrint && ready === key && (
        <div className="gift-tools">
          <button onClick={() => save(false)}>Скачать PNG</button>
          <button onClick={() => save(true)}>Скачать PDF · A6</button>
          <button
            onClick={() => {
              const canvas = card.current!;
              const copy = document.createElement("canvas");
              copy.width = canvas.width;
              copy.height = canvas.height;
              copy.className = "gift-print";
              copy.getContext("2d")!.drawImage(canvas, 0, 0);
              document.body.appendChild(copy);
              window.addEventListener("afterprint", () => copy.remove(), { once: true });
              window.print();
            }}
          >
            Печать
          </button>
        </div>
      )}
    </div>
  );
}
