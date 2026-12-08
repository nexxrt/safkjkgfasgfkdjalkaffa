import type { Metadata } from "next";
import "./globals.css";
import "@/styles/hypercord-template.css";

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
    <html lang="ru" className="dark" data-layout="team" data-compact="false" data-smooth-scroll="true" data-season="off">
      <body className="antialiased selection:bg-indigo-500/40">
        {children}
      </body>
    </html>
  );
}
