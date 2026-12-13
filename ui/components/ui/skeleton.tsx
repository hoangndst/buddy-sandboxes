import { cn } from "cn"

function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      aria-hidden="true"
      data-slot="skeleton"
      className={cn("motion-safe:animate-pulse rounded-none bg-muted", className)}
      {...props}
    />
  )
}

export { Skeleton }
