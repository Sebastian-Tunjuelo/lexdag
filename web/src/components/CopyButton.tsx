import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";

interface CopyButtonProps {
  value: string;
  label?: string;
  className?: string;
}

export function CopyButton({
  value,
  label = "Copiar hash",
  className,
}: CopyButtonProps) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      setCopied(false);
    }
  };

  return (
    <Button
      variant="ghost"
      size="icon"
      className={className}
      onClick={handleCopy}
      aria-label={copied ? "Copiado al portapapeles" : label}
      title={copied ? "Copiado" : label}
    >
      {copied ? (
        <Check className="h-3.5 w-3.5 text-[#1D6B44]" aria-hidden="true" />
      ) : (
        <Copy className="h-3.5 w-3.5 text-[#545863]" aria-hidden="true" />
      )}
    </Button>
  );
}
