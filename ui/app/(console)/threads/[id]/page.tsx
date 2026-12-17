import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { Transcript, type ThreadData } from "../thread";
export const instant = false;
export const metadata = { title: "Thread" };
export default async function ThreadPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const data = await gatewayGet<ThreadData>("threads/" + encodeURIComponent(id));
  if (!data) redirect("/login");
  return (
    <ConsoleLayout>
      <Transcript key={id} {...data} />
    </ConsoleLayout>
  );
}
