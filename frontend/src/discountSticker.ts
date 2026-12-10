/** One vector label, in PDF points (72 points per inch). No network or price writes. */
export function discountStickerPDF(discount: number): Blob {
  if (!Number.isInteger(discount) || discount < 1 || discount > 100) {
    throw new Error("Укажите целую скидку от 1 до 100%.");
  }
  const mm = 72 / 25.4;
  const label = `-${discount}%`;
  // Standard PDF Helvetica-Bold: digits 556, hyphen 333, percent 889 units.
  const textWidth = (333 + String(discount).length * 556 + 889) / 1000;
  const sx = (54 * mm) / textWidth;
  const sy = (34 * mm) / 0.752; // Glyph ink spans -23..729 font units.
  const stream = `BT /F1 1 Tf ${sx.toFixed(6)} 0 0 ${sy.toFixed(6)} ${(2 * mm).toFixed(6)} ${(3 * mm + sy * 0.023).toFixed(6)} Tm (${label}) Tj ET\n`;
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${(58 * mm).toFixed(6)} ${(40 * mm).toFixed(6)}] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>",
    `<< /Length ${stream.length} >>\nstream\n${stream}endstream`,
  ];
  // All output is ASCII, so string offsets are byte offsets in the PDF xref.
  let pdf = "%PDF-1.4\n";
  const offsets = [0];
  objects.forEach((object, index) => {
    offsets.push(pdf.length);
    pdf += `${index + 1} 0 obj\n${object}\nendobj\n`;
  });
  const xref = pdf.length;
  pdf += `xref\n0 ${offsets.length}\n0000000000 65535 f \n`;
  pdf += offsets
    .slice(1)
    .map((offset) => `${String(offset).padStart(10, "0")} 00000 n \n`)
    .join("");
  pdf += `trailer\n<< /Size ${offsets.length} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return new Blob([pdf], { type: "application/pdf" });
}

export function downloadDiscountSticker(discount: number) {
  const url = URL.createObjectURL(discountStickerPDF(discount));
  const link = document.createElement("a");
  link.href = url;
  link.download = `discount-${discount}-58x40.pdf`;
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 10000);
}
