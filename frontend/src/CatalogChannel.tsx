import { channelLabels } from "./adminCatalogLogic";

const logos: Record<string, string> = {
  ozon: "ozon.png",
  saby: "saby.svg",
  wb: "wildberries.png",
  wildberries: "wildberries.png",
  flowwow: "flowwow.png",
};

export function CatalogChannel({
  channel,
  withName = false,
}: {
  channel: string;
  withName?: boolean;
}) {
  const logo = logos[channel];
  const name = channelLabels[channel] || channel;
  return (
    <span className="catalog-channel" title={name}>
      {logo && (
        <img
          src={`/assets/catalog-channels/${logo}`}
          alt={withName ? "" : name}
          width={18}
          height={18}
        />
      )}
      {(withName || !logo) && name}
    </span>
  );
}
