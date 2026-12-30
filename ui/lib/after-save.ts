import { toast } from "@/components/ui/toast";

// Call this once an action worked. A failed reload must not read as a failed action, or people repeat it.
export async function reloadAfterSave(refresh: () => Promise<unknown>) {
  try {
    await refresh();
  } catch {
    toast.add({ title: "Could not refresh the list", description: "The action worked. Reload the page to see the result.", type: "warning" });
  }
}
