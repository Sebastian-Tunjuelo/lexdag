import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const alertVariants = cva(
  "rounded-md border px-4 py-3 text-sm leading-relaxed",
  {
    variants: {
      variant: {
        neutral: "border-[#C8C0B2] bg-[#F3EFE7] text-[#1E2028]",
        info: "border-[#9FB1C8] bg-[#EDF2F7] text-[#1E3A5F]",
        success: "border-[#8CC0A4] bg-[#EAF4EE] text-[#165435]",
        warning: "border-[#D6B06D] bg-[#FBF3E4] text-[#6E4006]",
        danger: "border-[#D99B9B] bg-[#FAEDED] text-[#7D1F1F]",
      },
    },
    defaultVariants: {
      variant: "neutral",
    },
  },
);

export interface AlertProps
  extends React.HTMLAttributes<HTMLDivElement>,
    VariantProps<typeof alertVariants> {}

export function Alert({ className, variant, role = "status", ...props }: AlertProps) {
  return (
    <div
      role={role}
      className={cn(alertVariants({ variant }), className)}
      {...props}
    />
  );
}

export function AlertTitle({
  className,
  ...props
}: React.HTMLAttributes<HTMLParagraphElement>) {
  return <p className={cn("font-semibold", className)} {...props} />;
}

export function AlertDescription({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("mt-1", className)} {...props} />;
}
