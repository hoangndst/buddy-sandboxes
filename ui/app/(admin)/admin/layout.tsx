import { redirect } from "next/navigation";
import { connection } from "next/server";
import { getSession } from "@/lib/session";

export default async function AdminLayout({ children }: { children: React.ReactNode }) {
  await connection();
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt) redirect("/login");
  if (session.identity?.role !== "admin") redirect("/");
  return children;
}
