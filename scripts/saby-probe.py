"""Разведка: какие идентификаторы номенклатуры отдаёт API СБИС.

Связка продаж маркетплейсов с товаром упирается в один вопрос — есть ли в
ответе `nomenclature/list` то, чем товар опознаётся на площадке. В карточке
СБИС видно, что у растения несколько кодов сразу: код товара `X941092466`,
два штрихкода EAN13 и штрихкод Ozon вида `OZN1851256804`, а ниже — «внешний
код» с артикулом площадки («араукария 40» для OZON и для Wildberries).
Документация метода перечисляет не все из них, поэтому спрашиваем саму
площадку.

Скрипт ничего не создаёт и не меняет. В журнал печатается форма ответа:
какие поля пришли, какого они типа, сколько в списках элементов и на что
похожи значения. Сами значения не печатаются — журнал публичного
репозитория читает кто угодно.
"""

import json
import os
import re
import urllib.parse
import urllib.request


def shape(value):
    """Описание значения без самого значения."""
    if value is None:
        return "пусто"
    if isinstance(value, bool):
        return "да/нет"
    if isinstance(value, (int, float)):
        return "число"
    if isinstance(value, list):
        if not value:
            return "список, пуст"
        return "список из %d, внутри %s" % (len(value), shape(value[0]))
    if isinstance(value, dict):
        if not value:
            return "объект, пуст"
        return "объект с полями: " + ", ".join(sorted(value)[:12])
    text = str(value).strip()
    if not text:
        return "строка, пуста"
    pattern = re.sub(r"\d", "9", re.sub(r"[A-Za-zА-Яа-яЁё]", "A", text))
    return "строка %d симв., шаблон %s" % (len(text), pattern[:24])


def request_json(request):
    with urllib.request.urlopen(request, timeout=60) as response:
        raw = response.read()
        try:
            return json.loads(raw)
        except UnicodeDecodeError:
            return json.loads(raw.decode("cp1251"))


required = ("SABY_APP_CLIENT_ID", "SABY_APP_SECRET", "SABY_SECRET_KEY", "SABY_POINT_ID")
missing = [name for name in required if not os.environ.get(name)]
if missing:
    raise SystemExit("не заданы: " + ", ".join(missing))

token = request_json(
    urllib.request.Request(
        "https://online.sbis.ru/oauth/service/",
        data=json.dumps(
            {
                "app_client_id": os.environ["SABY_APP_CLIENT_ID"],
                "app_secret": os.environ["SABY_APP_SECRET"],
                "secret_key": os.environ["SABY_SECRET_KEY"],
            }
        ).encode("utf-8"),
        headers={"Content-Type": "application/json"},
        method="POST",
    )
).get("token")
if not token:
    raise SystemExit("СБИС не вернул токен")

query = {
    "pointId": os.environ["SABY_POINT_ID"],
    "withBalance": "true",
    "withBarcode": "true",
    "pageSize": 50,
    "page": 0,
}
search = os.environ.get("SABY_PROBE_SEARCH", "").strip()
if search:
    query["searchString"] = search

result = request_json(
    urllib.request.Request(
        "https://api.sbis.ru/retail/v2/nomenclature/list?" + urllib.parse.urlencode(query),
        headers={"X-SBISAccessToken": token},
    )
)

items = result.get("nomenclatures") or result.get("items") or result.get("result") or []
print("Ответ верхнего уровня, поля:", ", ".join(sorted(result)))
print("Позиций в ответе:", len(items))

# Поиск возвращает и разделы каталога, причём первым. У раздела нет ни
# артикула, ни штрихкодов, и если судить по нему — выйдет, что их нет ни у
# кого. Смотрим только на товары.
products = [item for item in items if not item.get("isParent")]
print("Из них товаров (не разделов):", len(products))
if not products:
    raise SystemExit("товаров не нашлось — уточните SABY_PROBE_SEARCH")

def native(ident):
    call = {"jsonrpc":"2.0", "protocol":6,"id":1,"method":"Nomenclature.Read","params":{"Id":int(ident),"AdditionalFields":["MeasureUnit","Modifiers","TypeCategory","Type","Accounting"],"Option":{"_type":"record","s":[],"d":[]}}}
    card = request_json(urllib.request.Request("https://online.sbis.ru/service/?srv=1",data=json.dumps(call).encode(),headers={"X-SBISAccessToken":token,"Content-Type":"application/json-rpc;charset=utf-8"}))["result"]
    return dict(zip((f["n"] for f in card["s"]),card["d"]))
for item in products[:3]:
    record=native(item['id'])
    u=record.get('MeasureUnit')
    print("unit",type(u).__name__,len(u or []),type(u[0]).__name__ if u else '-', 'piece',bool(u and '796' in str(u[0])), 'kit',record.get('TypeCategory')==9, 'accounting',record.get('Accounting') in (0,1))
    m=record['Modifiers']
    for data in m['d'][:4]:
        row=dict(zip((f['n'] for f in m['s']),data))
        if not row.get('IsKitComposition'):continue
        units=native(row['Nomenclature']).get('MeasureUnit')
        print('component',bool(units),'same-base',row.get('BaseMeasureUnit')==units,'first',bool(units and units[0]==row.get('ЕИУ')),'type',type(row.get('ЕИУ')).__name__, 'unit-keys',sorted(json.loads(row['ЕИУ']))[:4] if str(row.get('ЕИУ')).startswith('{') else '-')
        if units:
            source=json.loads(units[0])
            dest=json.loads(row['ЕИУ'])
            print("measure shape", sorted(source.keys()),sorted(source.get('base',{}).keys()),sorted(dest.get('base',{}).keys()),source==dest,source.get('base')==dest.get('base'),dest.get('qty')==1,source.get('qty')==1, "accounting dictionary",record['Accounting'] if type(record['Accounting']) is int else 'missing')
