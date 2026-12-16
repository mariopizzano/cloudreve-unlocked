import { Box, Divider, IconButton, Link, Skeleton, Typography } from "@mui/material";
import Grid from "@mui/material/Grid2";
import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { deleteStoragePolicy, getStoragePolicyDetail } from "../../../api/api";
import { StoragePolicy, StoragePolicyOverviewItem } from "../../../api/dashboard";
import { PolicyType } from "../../../api/explorer";
import { useAppDispatch } from "../../../redux/hooks";
import { confirmOperation } from "../../../redux/thunks/dialog";
import { sizeToString } from "../../../util";
import { NoWrapBox, SquareChip } from "../../Common/StyledComponents";
import Delete from "../../Icons/Delete";
import Info from "../../Icons/Info";
import { BorderedCardClickableBaImg } from "../Common/AdminCard";
import { PolicyPropsMap } from "./StoragePolicySetting";

export interface StoragePolicyCardProps {
  policy?: StoragePolicy;
  overview?: StoragePolicyOverviewItem;
  onRefresh?: () => void;
  loading?: boolean;
}

const StoragePolicyCard = ({ policy, overview, onRefresh, loading }: StoragePolicyCardProps) => {
  const { t } = useTranslation("dashboard");
  const dispatch = useAppDispatch();
  const [detail, setDetail] = useState<StoragePolicy | undefined>(undefined);
  const [deleteLoading, setDeleteLoading] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const navigate = useNavigate();

  const loadDetail = useCallback(
    (e: React.MouseEvent<HTMLAnchorElement>) => {
      e.preventDefault();
      e.stopPropagation();
      if (policy) {
        setDetailLoading(true);
        dispatch(getStoragePolicyDetail(policy.id, true)).then((res) => {
          setDetail(res);
          setDetailLoading(false);
        });
      }
    },
    [policy, dispatch],
  );

  const handleDelete = useCallback(
    (e: React.MouseEvent<HTMLButtonElement>) => {
      e.stopPropagation();
      dispatch(confirmOperation(t("policy.deletePolicyConfirmation", { name: policy?.name ?? "" }))).then(() => {
        setDeleteLoading(true);
        dispatch(deleteStoragePolicy(policy?.id ?? 0))
          .then(() => {
            onRefresh?.();
          })
          .finally(() => {
            setDeleteLoading(false);
          });
      });
    },
    [policy, dispatch, onRefresh],
  );

  // If loading is true, render a skeleton placeholder
  if (loading) {
    return (
      <Grid
        size={{
          xs: 12,
          md: 6,
          lg: 4,
        }}
      >
        <BorderedCardClickableBaImg img="/static/img/local.png">
          <Box
            sx={{
              display: "flex",
              justifyContent: "space-between",
              alignItems: "center",
            }}
          >
            <Typography variant="subtitle1" fontWeight={600}>
              <Skeleton variant="text" width={100} />
            </Typography>
            <Typography variant="body2" color="text.secondary">
              <Skeleton variant="text" width={100} />
            </Typography>
          </Box>
          <NoWrapBox>
            <Skeleton variant="text" width={60} height={25} sx={{ mr: 1 }} />
          </NoWrapBox>
          <Divider sx={{ my: 1 }} />
          <Box
            sx={{
              display: "flex",
              justifyContent: "space-between",
              alignItems: "center",
            }}
          >
            <Skeleton variant="text" width="40%" height={20} />
            <Skeleton variant="circular" width={30} height={30} />
          </Box>
        </BorderedCardClickableBaImg>
      </Grid>
    );
  }

  return (
    <Grid
      size={{
        xs: 12,
        md: 6,
        lg: 4,
      }}
    >
      <BorderedCardClickableBaImg
        onClick={() => navigate(`/admin/policy/${policy?.id}`)}
        img={policy ? PolicyPropsMap[policy.type].img : undefined}
      >
        <Box
          sx={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
          }}
        >
          <Typography variant="subtitle1" fontWeight={600}>
            {policy?.name}
          </Typography>
          {policy && (
            <Typography variant="body2" color="text.secondary">
              {t(PolicyPropsMap[policy.type].name)}
            </Typography>
          )}
        </Box>
        <NoWrapBox>
          {policy?.type === PolicyType.load_balance && (
            <SquareChip
              sx={{ mr: 1 }}
              size="small"
              variant="outlined"
              color="primary"
              label={t("policy.xChildPolicies", {
                count: policy.settings?.members?.length ?? 0,
              })}
            />
          )}
          {policy?.edges.groups?.map((group) => (
            <SquareChip sx={{ mr: 1 }} key={group.name} label={group.name} size="small" />
          ))}
          {(!policy?.edges.groups || policy.edges.groups.length === 0) && (
            <Box sx={{ display: "flex", alignItems: "center", minHeight: "25px" }} color={"text.secondary"}>
              <Info sx={{ mr: 0.5, fontSize: 20 }} />
              <Typography variant="caption">{t("policy.noGroupBinded")}</Typography>
            </Box>
          )}
        </NoWrapBox>
        {overview && (overview.default_groups.length > 0 || overview.mounted_folders.length > 0) && (
          <Box sx={{ mt: 0.5 }}>
            {overview.default_groups.length > 0 && (
              <Typography variant="caption" color="text.secondary" display="block">
                {t("policy.defaultForGroups")}: {overview.default_groups.join(", ")}
              </Typography>
            )}
            {overview.mounted_folders.length > 0 && (
              <Box sx={{ display: "flex", alignItems: "center", flexWrap: "wrap", gap: 0.5, mt: 0.5 }}>
                <Typography variant="caption" color="text.secondary">
                  {t("policy.mountedFolders")}:
                </Typography>
                {overview.mounted_folders.map((folder) => (
                  <SquareChip key={folder.id} size="small" variant="outlined" label={folder.path} />
                ))}
              </Box>
            )}
          </Box>
        )}
        <Divider sx={{ my: 1 }} />
        <Box
          sx={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
          }}
        >
          <Typography variant="body2" color="text.secondary">
            {detailLoading ? (
              <Skeleton variant="text" width={30} />
            ) : overview ? (
              t("policy.policySummary", {
                count: overview.entities_count,
                size: sizeToString(overview.entities_size),
              })
            ) : detail ? (
              t("policy.policySummary", {
                count: detail.entities_count ?? 0,
                size: sizeToString(detail.entities_size ?? 0),
              })
            ) : (
              <Link underline="hover" href="#/" onClick={loadDetail}>
                {t("policy.loadSummary")}
              </Link>
            )}
          </Typography>

          <IconButton size="small" onClick={handleDelete}>
            <Delete fontSize="small" />
          </IconButton>
        </Box>
      </BorderedCardClickableBaImg>
    </Grid>
  );
};

export default StoragePolicyCard;
