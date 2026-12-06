import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "HyperCord",
  description: "Приватный E2EE мессенджер",
  manifest: "/manifest.webmanifest",
  icons: {
    icon: "/favicon.svg",
  },
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="ru" className="dark">
      <body className="bg-[#1e1f22] text-zinc-100 antialiased selection:bg-indigo-500/40">
        {children}
      </body>
    </html>
  );
}
