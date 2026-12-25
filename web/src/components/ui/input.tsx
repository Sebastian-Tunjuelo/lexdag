import * as React from "react";
import { cn } from "@/lib/utils";

export const Input = React.forwardRef<
  HTMLInputElement,
  React.InputHTMLAttributes<HTMLInputElement>
>(({ className, type = "text", ...props }, ref) => (
  <input
    ref={ref}
    type={type}
    className={cn(
      "flex h-9 w-full rounded-md border border-[#8F8677] bg-white px-3 py-1.5 text-sm text-[#1E2028] placeholder:text-[#6B6F7A] transition-colors focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-[#1E3A5F] disabled:cursor-not-allowed disabled:bg-[#F3EFE7] disabled:opacity-60 aria-[invalid=true]:border-[#9B2C2C]",
      className,
    )}
    {...props}
  />
));
Input.displayName = "Input";
