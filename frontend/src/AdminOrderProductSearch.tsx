import type { Product } from "./adminTypes";
import { money } from "./adminShared";
import { AdminProductSearch } from "./AdminProductSearch";

export type OrderProductChoice = Pick<
  Product,
  "name" | "sku" | "price" | "stock" | "variantLabel"
> &
  Partial<
    Pick<
      Product,
      | "id"
      | "productCode"
      | "latinName"
      | "packageLengthCm"
      | "packageWidthCm"
      | "packageHeightCm"
      | "packageWeightGrams"
    >
  > & { article?: string };

export function AdminOrderProductSearch({
  products,
  ...props
}: {
  products: OrderProductChoice[];
  value: string;
  disabled: boolean;
  onChange: (sku: string) => void;
}) {
  return (
    <AdminProductSearch
      {...props}
      label="Добавить товар в заказ"
      clearOnSearch
      options={products.map((product) => ({
        value: product.sku,
        name:
          product.name +
          (product.variantLabel && !product.name.includes(product.variantLabel)
            ? ` · ${product.variantLabel}`
            : ""),
        detail: `${product.article ?? product.sku} · ${money.format(product.price)} · остаток ${product.stock}`,
        search: `${product.latinName ?? ""} ${product.productCode ?? ""}`,
      }))}
    />
  );
}
