import * as React from "react";
import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-md text-sm font-medium transition-colors disabled:pointer-events-none disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#1E3A5F] cursor-pointer",
  {
    variants: {
      variant: {
        default: "bg-[#1E3A5F] text-white hover:bg-[#162B47]",
        outline:
          "border border-[#8F8677] bg-white text-[#1E2028] hover:bg-[#F3EFE7]",
        secondary:
          "bg-[#F3EFE7] text-[#1E2028] border border-[#C8C0B2] hover:bg-[#E8E1D4]",
        destructive:
          "bg-[#9B2C2C] text-white hover:bg-[#7D2222]",
        success:
          "bg-[#1D6B44] text-white hover:bg-[#165435]",
        ghost: "text-[#1E2028] hover:bg-[#EFEAE0]",
        link: "text-[#1E3A5F] underline-offset-4 hover:underline p-0 h-auto",
      },
      size: {
        default: "h-9 px-4 py-2",
        sm: "h-8 rounded-md px-3 text-xs",
        lg: "h-10 rounded-md px-5 text-sm",
        icon: "h-8 w-8",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  },
);

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, asChild = false, type = "button", ...props }, ref) => {
    const Comp = asChild ? Slot : "button";
    return (
      <Comp
        className={cn(buttonVariants({ variant, size, className }))}
        ref={ref}
        type={asChild ? undefined : type}
        {...props}
      />
    );
  },
);
Button.displayName = "Button";
