export type CatalogProduct = {
  id: string;
  sku: string;
  name: string;
  latin: string;
  price: number;
  image: string;
  size: string;
  stock: number;
  hasIncomingStock?: boolean;
  expectedArrivalDate?: string;
};
export type ProductAttribute = {
  code: string;
  name: string;
  unit?: string;
  value: string | number | boolean | string[];
  displayValue?: string | number | string[];
  options?: string[];
  optionLabels?: Record<string, string>;
  badge: boolean;
  filterable?: boolean;
  summaryPosition?: number;
  showInCharacteristics?: boolean;
};
export type ProductVariant = {
  contentOverrides?: Partial<
    Pick<
      ProductDetail,
      | "name"
      | "description"
      | "shortDescription"
      | "careInstructions"
      | "plantKind"
      | "lightLevel"
      | "watering"
      | "heightClass"
      | "careLevel"
      | "placement"
      | "petSafety"
      | "growthHabit"
      | "importantWarnings"
      | "passport"
    >
  > & { latinName?: string };
  id: number;
  sku: string;
  label: string;
  price: number;
  stock: number;
  hasIncomingStock?: boolean;
  expectedArrivalDate?: string;
  heightCm?: number;
  potDiameterCm?: number;
  wholesaleMinQty: number;
  images: string[];
  attributes: ProductAttribute[];
};
export function selectedAttributes(product: ProductDetail, variant?: ProductVariant) {
  const values = new Map(product.attributes.map((field) => [field.code, field]));
  for (const field of variant?.attributes || []) {
    if (field.value == null) values.delete(field.code);
    else values.set(field.code, field);
  }
  return [...values.values()];
}
export type FAQItem = { question: string; answer: string };
export type PlantPassportData = {
  origin?: string;
  lighting?: string;
  watering?: string;
  humidity?: string;
  temperature?: string;
  soil?: string;
  fertilizer?: string;
  repotting?: string;
  careDifficulty?: string;
  growthRate?: string;
  matureSize?: string;
  toxicity?: string;
  problems?: string;
  pests?: string;
  faq?: FAQItem[];
};
export type ProductReview = {
  id: number;
  rating: number;
  text: string;
  author: string;
  date: string;
  verifiedPurchase: boolean;
  photos: string[] | null;
  media?: Array<{ url: string; contentType: string }> | null;
};
export type ProductDetail = {
  cover?: string;
  categoryId?: number;
  id: string;
  name: string;
  latin: string;
  shortDescription: string;
  description: string;
  careInstructions: string;
  images: string[];
  variants: ProductVariant[];
  recommendations: CatalogProduct[];
  catalogSection: string;
  plantKind?: string;
  lightLevel?: string;
  watering?: string;
  heightClass?: string;
  careLevel?: string;
  placement?: string;
  petSafety?: string;
  growthHabit?: string;
  passport: PlantPassportData;
  importantWarnings: string[];
  rating: number;
  reviewsCount: number;
  reviews: ProductReview[];
  attributes: ProductAttribute[];
};

// Attribute codes are stable machine values. The API now carries labels for
// owner-defined options; this fallback only covers the seeded catalogue.
export const attributeLabels: Record<string, string> = {
  warm: "Тёплая (+20…+27 °C)",
  cool: "Прохладная (+10…+19 °C)",
  cold: "Холодная (0…+9 °C)",
  plain: "Однотонная",
  variegated: "Вариегатная",
  patterned: "Узорчатая",
  tree: "Деревце",

  sunny: "Прямое солнце",
  diffused: "Рассеянный свет",
  low_light: "Полутень",
  frequent: "Частый",
  moderate: "Умеренный",
  rare: "Редкий",
  low: "Низкая",
  medium: "Средняя",
  high: "Высокая",
  easy: "Лёгкий",
  demanding: "Требовательный",
  non_toxic: "Нетоксично",
  toxic: "Токсично",
  unknown: "Не проверено",
  safe: "Безопасно",
  caution: "С осторожностью",
  bathroom: "Ванная",
  bedroom: "Спальня",
  office: "Офис",
  nursery: "Детская",
  living_room: "Гостиная",
  kitchen: "Кухня",
  upright: "Вертикальная",
  bushy: "Кустовая",
  trailing: "Ампельная",
  climbing: "Вьющаяся",
  rosette: "Розетка",
  palm: "Пальма",
  cactus: "Кактус",
  bonsai: "Бонсай",
  succulent: "Суккулент",
  fern: "Папоротник",
  orchid: "Орхидея",
  flowering: "Цветущее",
  decorative_leaf: "Декоративно-лиственное",
  cachepot: "Кашпо",
  planting_pot: "Горшок",
  planter: "Вазон",
  hanging: "Подвесное",
  self_watering: "С автополивом",
  ceramic: "Керамика",
  plastic: "Пластик",
  terracotta: "Терракота",
  concrete: "Бетон",
  metal: "Металл",
  glass: "Стекло",
  wood: "Дерево",
  fiberstone: "Файберстоун",
  textile: "Текстиль",
  round: "Круглая",
  square: "Квадратная",
  rectangular: "Прямоугольная",
  oval: "Овальная",
  other: "Другая",
  indoor: "Для дома",
  outdoor: "Для улицы",
  both: "Для дома и улицы",
  liquid: "Жидкость",
  granules: "Гранулы",
  powder: "Порошок",
  sticks: "Палочки",
  tablets: "Таблетки",
  spray: "Спрей",
  mineral: "Минеральное",
  organic: "Органическое",
  organomineral: "Органоминеральное",
  microbial: "Микробиологическое",
  root: "Корневая подкормка",
  foliar: "По листу",
  soil_mixing: "Внесение в грунт",
  support: "Опоры и подвязки",
  tool: "Инструменты",
  watering: "Полив",
  care: "Уход",
  protection: "Защита",
  decor: "Декор",
  propagation: "Размножение",
};

export const attributeLabel = (value: string | number | boolean) => {
  if (typeof value === "boolean") return value ? "Есть" : "Нет";
  const key = String(value);
  return attributeLabels[key] || key.replaceAll("_", " ");
};

export const attributeValue = (value: string | number | boolean | string[], unit?: string) => {
  const values = Array.isArray(value) ? value : [value];
  return `${values.map(attributeLabel).join(", ")}${unit ? ` ${unit}` : ""}`;
};

// PIM display text is authoritative. Machine values remain available for
// filters and business logic; the seeded map only covers metadata-free data.
export const displayAttributeValue = (
  attribute: Pick<ProductAttribute, "value" | "displayValue" | "optionLabels" | "unit">,
) => {
  const { value, displayValue, optionLabels, unit } = attribute;
  if (displayValue !== undefined && displayValue !== null) {
    const displayed = Array.isArray(displayValue) ? displayValue : [displayValue];
    return `${displayed.join(", ")}${unit ? ` ${unit}` : ""}`;
  }
  const values = Array.isArray(value) ? value : [value];
  const displayed = values.map((item) =>
    typeof item === "string" && optionLabels?.[item] ? optionLabels[item] : attributeLabel(item),
  );
  return `${displayed.join(", ")}${unit ? ` ${unit}` : ""}`;
};

export const money = (value: number) =>
  new Intl.NumberFormat("ru-RU", {
    style: "currency",
    currency: "RUB",
    maximumFractionDigits: 0,
  }).format(value);
export const stars = (rating: number) =>
  `${"★".repeat(Math.round(rating))}${"☆".repeat(5 - Math.round(rating))}`;
