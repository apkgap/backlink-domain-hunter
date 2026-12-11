import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"
import { Slot } from "radix-ui"

const badgeVariants = cva(
  "group/badge inline-flex h-5 w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-4xl border border-transparent px-2 py-0.5 text-xs font-medium whitespace-nowrap transition-all focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 has-data-[icon=inline-end]:pr-1.5 has-data-[icon=inline-start]:pl-1.5 aria-invalid:border-destructive aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 [&>svg]:pointer-events-none [&>svg]:size-3!",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground [a]:hover:bg-primary/80",
        secondary:
          "bg-secondary text-secondary-foreground [a]:hover:bg-secondary/80",
        destructive:
          "bg-destructive/10 text-destructive focus-visible:ring-destructive/20 dark:bg-destructive/20 dark:focus-visible:ring-destructive/40 [a]:hover:bg-destructive/20",
        outline:
          "border-border text-foreground [a]:hover:bg-muted [a]:hover:text-muted-foreground",
        ghost:
          "hover:bg-muted hover:text-muted-foreground dark:hover:bg-muted/50",
        link: "text-primary underline-offset-4 hover:underline",
        /* Status variants — custom theme tokens from globals.css (@theme inline),
           per the mandated table in docs/05 §4.2: available=green (domain for
           sale), active=normal link, broken=orange 404, blocked=purple
           (WAF/5xx/timeout — inconclusive), manual=needs manual check,
           boilerplate=gray. No raw Tailwind palette colors. */
        available:
          "border-transparent bg-status-available/15 text-status-available",
        active: "border-transparent bg-status-active/15 text-status-active",
        manual: "border-transparent bg-status-manual/15 text-status-manual",
        broken: "border-transparent bg-status-broken/15 text-status-broken",
        blocked: "border-transparent bg-status-blocked/15 text-status-blocked",
        boilerplate:
          "border-transparent bg-status-boilerplate/15 text-status-boilerplate",
        dead: "border-transparent bg-status-dead/15 text-status-dead",
        warning: "border-transparent bg-status-warning/15 text-status-warning",
        info: "border-transparent bg-status-info/15 text-status-info",
        pending: "border-transparent bg-status-pending/15 text-status-pending",
        parked: "border-transparent bg-status-parked/15 text-status-parked",
        soft404: "border-transparent bg-status-soft404/15 text-status-soft404",
        hijack: "border-transparent bg-status-hijack/15 text-status-hijack",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function Badge({
  className,
  variant = "default",
  asChild = false,
  ...props
}: React.ComponentProps<"span"> &
  VariantProps<typeof badgeVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot.Root : "span"

  return (
    <Comp
      data-slot="badge"
      data-variant={variant}
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    />
  )
}

export { Badge, badgeVariants }
