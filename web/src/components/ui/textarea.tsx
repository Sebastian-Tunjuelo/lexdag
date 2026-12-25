import * as React from "react";
import { cn } from "@/lib/utils";

export const Textarea = React.forwardRef<
  HTMLTextAreaElement,
  React.TextareaHTMLAttributes<HTMLTextAreaElement>
>(({ className, ...props }, ref) => (
  <textarea
    ref={ref}
    className={cn(
      "flex min-h-[84px] w-full rounded-md border border-[#8F8677] bg-white px-3 py-2 text-sm text-[#1E2028] placeholder:text-[#6B6F7A] transition-colors focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-[#1E3A5F] disabled:cursor-not-allowed disabled:bg-[#F3EFE7] disabled:opacity-60 aria-[invalid=true]:border-[#9B2C2C]",
      className,
    )}
    {...props}
  />
));
Textarea.displayName = "Textarea";
