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

def rec(**fields):
    return {"_type":"record","s":[{"n":k,"t":{int:"Число целое",bool:"Логическое",str:"Строка",list:{"n":"Массив","t":"Число целое"}}[type(v)]} for k,v in fields.items()],"d":list(fields.values())}
def read(method,fields,extra=[]):
    params={"Фильтр":rec(**fields),"Сортировка":None,"Навигация":rec(ЕстьЕще=True,Страница=0,РазмерСтраницы=100),"ДопПоля":extra}
    call={"jsonrpc":"2.0","protocol":6,"id":1,"method":method,"params":params}
    res=request_json(urllib.request.Request("https://online.sbis.ru/service/?srv=1",data=json.dumps(call).encode(),headers={"X-SBISAccessToken":token,"Content-Type":"application/json-rpc;charset=utf-8"}))
    if "error" in res:
        print("SCHEMA",method,"error",res["error"].get("code"))
        return []
    rs=res["result"]
    fields=[i["n"] for i in rs["s"]]
    print("SCHEMA",method,len(rs["d"]),fields)
    return [dict(zip(fields,row)) for row in rs["d"]]
for pl in read("Marketplace.PriceList",{})[:2]:
    rows=read("NomenclatureMarketplace.List",dict(PriceListHierarchy=[pl["Id"]],ExpandSeveralLevel=True,SearchString="трио",GetPath=0,PriceListBasePrice=True),["Name","Price","Marketplace","PriceList","CharacteristicPartyCode","BalanceObjectUI"])
    for row in rows:
        m=row.get("Marketplace") or {}
        if "суккулент" not in str(m.get("Code")).lower(): continue
        def typ(v):
            if isinstance(v,dict): return [k for k in v.keys() if k in ['Id','Code','Name','Nomenclature','@Номенклатура','NomenclatureId','id','Article','Barcode']]
            if isinstance(v,list): return [typ(i) for i in v[:1]]
            return [type(v).__name__,len(str(v)),str(v).isdigit(),str(v).lower()=="суккулент трио"]
        print("DETAIL",[(k,typ(m.get(k))) for k in ["Code","CodeRaw","SKU","MarketplaceExternalId","MarketplaceId","Barcode","LinkedNomenclature","CharacteristicMatch"]],[(k,[x for x in ["ozon","wildberries","wb"] if x in str(pl[k]).lower()]) for k in ["Name","IntegrationName","ConnectionName"]],row.get('SearchResultCount')==len(rows))
