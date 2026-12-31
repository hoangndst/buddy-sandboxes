import type { Metadata } from "next";
import { Geist_Mono, Inter } from "next/font/google";
import "./globals.css";
import { cn } from "@/lib/utils";
import { ThemeProvider } from "@teispace/next-themes";
import { Toaster } from "@/components/ui/toast";
import { InlineScript } from "@/components/inline-script";
import { AppearanceSync } from "@/components/appearance-sync";
import { appearanceScript } from "@/lib/appearance";

const inter = Inter({ subsets: ["latin"], variable: "--font-inter" });

const geistMono = Geist_Mono({
  variable: "--font-geist-mono",
  subsets: ["latin"],
});

export const metadata: Metadata = {
  title: { default: "Buddy Sandboxes", template: "%s | Buddy Sandboxes" },
  description: "Operate cloud-native development sandboxes.",
  icons: {
    icon: [
      { url: "/buddy-favicon.svg", type: "image/svg+xml" },
      { url: "/buddy-favicon-32.png", type: "image/png", sizes: "32x32" },
      { url: "/buddy-favicon-512.png", type: "image/png", sizes: "512x512" },
      { url: "/buddy-favicon.ico", type: "image/x-icon" },
    ],
    shortcut: "/buddy-favicon.ico",
    apple: "/buddy-favicon-180.png",
  },
};

export default function RootLayout({ children }: LayoutProps<"/">) {
  return (
    <html
      lang="en"
      suppressHydrationWarning
      className={cn("min-h-full", "antialiased", inter.variable, geistMono.variable, "font-sans")}
    >
      <head><InlineScript html={appearanceScript} /></head>
      <body className="min-h-full flex flex-col"><AppearanceSync /><ThemeProvider attribute="class" defaultTheme="system" enableSystem storage="local" disableTransitionOnChange>{children}<Toaster /></ThemeProvider></body>
    </html>
  );
}
