import { Tooltip } from "@mui/material";
import { useTranslation } from "react-i18next";
import { PolicyType, StoragePolicy } from "../../../api/explorer.ts";
import { SquareChip } from "../../Common/StyledComponents.tsx";

export interface StoragePolicyBadgeProps {
  policy?: StoragePolicy;
  inherited?: boolean;
}

const StoragePolicyBadge = ({ policy, inherited }: StoragePolicyBadgeProps) => {
  const { t } = useTranslation();
  if (!policy || !policy.name) {
    return null;
  }

  const remote = policy.type !== PolicyType.local;
  const title = inherited
    ? t("application:fileManager.storagePolicyInheritedTip", {
        policy: policy.name,
        type: policy.type,
        defaultValue: "New uploads here go to {{policy}} ({{type}}), inherited from the folder above",
      })
    : t("application:fileManager.storagePolicyTip", {
        policy: policy.name,
        type: policy.type,
        defaultValue: "Stored on {{policy}} ({{type}})",
      });

  return (
    <Tooltip title={title} disableInteractive>
      <SquareChip
        size="small"
        variant="outlined"
        color={remote ? "warning" : "default"}
        label={policy.name}
        onClick={(e) => {
          e.stopPropagation();
          e.preventDefault();
        }}
        onDoubleClick={(e) => e.stopPropagation()}
        sx={{
          height: 18,
          fontSize: "0.68rem",
          maxWidth: 150,
          flexShrink: 0,
          pointerEvents: "auto",
          "& .MuiChip-label": {
            px: 0.75,
            overflow: "hidden",
            textOverflow: "ellipsis",
          },
        }}
      />
    </Tooltip>
  );
};

export default StoragePolicyBadge;
