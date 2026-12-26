"use client";

import { useMemo } from "react";
import qrcode from "qrcode-generator";

const QUIET = 4; // margen en módulos que pide el estándar: sin él, las cámaras fallan sobre fondo oscuro

/** Matriz del QR (true = módulo negro). Corrección M: tolera reflejos sin hacer el código muy denso. */
export function qrMatrix(text: string): boolean[][] {
  const qr = qrcode(0, "M");
  qr.addData(text);
  qr.make();
  const n = qr.getModuleCount();
  return Array.from({ length: n }, (_, r) => Array.from({ length: n }, (_, c) => qr.isDark(r, c)));
}

/** QR como SVG: negro puro sobre un cuadrado blanco, sin suavizado. */
export default function Qr({ value, label }: { value: string; label: string }) {
  const { d, size } = useMemo(() => {
    const m = qrMatrix(value);
    let path = "";
    m.forEach((row, r) => {
      for (let c = 0; c < row.length; c++) {
        if (!row[c]) continue;
        let w = 1;
        while (c + w < row.length && row[c + w]) w++;
        path += `M${c + QUIET} ${r + QUIET}h${w}v1h-${w}z`;
        c += w - 1;
      }
    });
    return { d: path, size: m.length + QUIET * 2 };
  }, [value]);
  return (
    <svg className="qr" viewBox={`0 0 ${size} ${size}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={size} height={size} fill="#fff" />
      <path d={d} fill="#000" />
    </svg>
  );
}
