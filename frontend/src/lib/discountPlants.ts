export type DiscountPlant = {
  id: number;
  cartKey: string;
  article: string;
  name: string;
  label: string;
  description?: string;
  price: number;
  discountedPrice: number;
  discountPercent: number;
  image: string;
};
