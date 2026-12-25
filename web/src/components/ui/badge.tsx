import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const badgeVariants = cva(
  "inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap",
  {
    variants: {
      variant: {
        neutral: "border-[#C8C0B2] bg-[#F3EFE7] text-[#1E2028]",
        info: "border-[#9FB1C8] bg-[#EDF2F7] text-[#1E3A5F]",
        success: "border-[#8CC0A4] bg-[#EAF4EE] text-[#1D6B44]",
        danger: "border-[#D99B9B] bg-[#FAEDED] text-[#9B2C2C]",
        warning: "border-[#D6B06D] bg-[#FBF3E4] text-[#8A5008]",
      },
    },
    defaultVariants: {
      variant: "neutral",
    },
  },
);

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, variant, ...props }: BadgeProps) {
  return (
    <span className={cn(badgeVariants({ variant }), className)} {...props} />
  );
}
