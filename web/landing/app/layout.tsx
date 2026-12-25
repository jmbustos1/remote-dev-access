import type { Metadata, Viewport } from "next";
import { Inter, JetBrains_Mono } from "next/font/google";
import "./globals.css";

// Las mismas familias que aetern.dev. Next las descarga al compilar y las sirve
// desde el propio sitio: el visitante no le pide nada a Google.
const inter = Inter({ subsets: ["latin"], variable: "--font-inter", display: "swap" });
const jetbrains = JetBrains_Mono({
  subsets: ["latin"],
  weight: ["400", "500", "600", "700"],
  variable: "--font-jetbrains",
  display: "swap",
});

export const metadata: Metadata = {
  metadataBase: new URL("https://netspider.aetern.dev"),
  title: "NetSpider — your machines, one thread away",
  description:
    "A direct P2P terminal between your phone and your computers. No open ports, no third-party VPN, encrypted end to end. Open source.",
  openGraph: {
    type: "website",
    url: "https://netspider.aetern.dev",
    siteName: "NetSpider",
    title: "NetSpider — your machines, one thread away",
    description: "A direct P2P terminal between your phone and your computers. No open ports, encrypted end to end.",
    locale: "en_US",
  },
};

export const viewport: Viewport = { themeColor: "#050506" };

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" className={`${inter.variable} ${jetbrains.variable}`}>
      <body>{children}</body>
    </html>
  );
}
