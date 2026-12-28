import { Handle, Position, type NodeProps } from "@xyflow/react";
import { GitMerge, Shield, ShieldCheck } from "lucide-react";
import type { CommitDagFlowNode } from "@/lib/dag-layout";
import { cn, shortHash, signerTypeLabel } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";

export function CommitDagNode({ data }: NodeProps<CommitDagFlowNode>) {
  const {
    commit,
    branchPointers,
    isGenesis,
    isMerge,
    hasGateAttestation,
    selected,
  } = data;

  const shortId = shortHash(commit.commit_hash, 12);

  return (
    <div
      data-testid={`dag-node-${shortId}`}
      data-commit-hash={commit.commit_hash}
      className={cn(
        "w-[238px] rounded-lg border bg-white p-3 text-left transition-shadow",
        selected
          ? "border-2 border-[#1E3A5F] shadow-[0_0_0_3px_rgba(30,58,95,0.16)]"
          : "border-[#C8C0B2] shadow-[0_1px_2px_rgba(30,32,40,0.06)] hover:border-[#8F8677]",
      )}
    >
      <Handle
        type="target"
        position={Position.Left}
        isConnectable={false}
        className="!h-2 !w-2 !border-[#8F8677] !bg-[#FAF8F4]"
      />

      {branchPointers.length > 0 ? (
        <div className="mb-1.5 flex flex-wrap gap-1">
          {branchPointers.map((bp) => (
            <Badge
              key={bp.name}
              variant={bp.isProtected ? "info" : "neutral"}
              className="gap-1 font-mono text-[10px]"
            >
              {bp.isProtected ? (
                <Shield className="h-2.5 w-2.5" aria-hidden="true" />
              ) : null}
              {bp.name}
            </Badge>
          ))}
        </div>
      ) : null}

      <div className="flex items-center justify-between gap-2">
        <span className="font-mono text-xs font-semibold text-[#1E3A5F]">
          {shortId}
        </span>
        <span className="rounded bg-[#F3EFE7] px-1.5 py-0.5 text-[10px] font-medium text-[#545863]">
          {signerTypeLabel(commit.signer_type)}
        </span>
      </div>

      <p
        className="mt-1 line-clamp-2 text-xs font-medium leading-snug text-[#1E2028]"
        title={commit.message}
      >
        {commit.message}
      </p>

      {(isGenesis || isMerge || hasGateAttestation) ? (
        <div className="mt-2 flex flex-wrap gap-1">
          {isGenesis ? (
            <Badge variant="neutral" className="text-[10px]">
              Génesis C0
            </Badge>
          ) : null}
          {isMerge ? (
            <Badge variant="info" className="gap-0.5 text-[10px]">
              <GitMerge className="h-2.5 w-2.5" aria-hidden="true" />
              Fusión
            </Badge>
          ) : null}
          {hasGateAttestation ? (
            <Badge variant="success" className="gap-0.5 text-[10px]">
              <ShieldCheck className="h-2.5 w-2.5" aria-hidden="true" />
              Compuerta atestada
            </Badge>
          ) : null}
        </div>
      ) : null}

      <Handle
        type="source"
        position={Position.Right}
        isConnectable={false}
        className="!h-2 !w-2 !border-[#8F8677] !bg-[#FAF8F4]"
      />
    </div>
  );
}
