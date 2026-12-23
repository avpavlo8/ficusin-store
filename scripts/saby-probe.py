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

def search(term):
    q=urllib.parse.urlencode(dict(pointId=os.environ["SABY_POINT_ID"],searchString=term,pageSize=100,page=0,withBarcode="true"))
    rs=request_json(urllib.request.Request("https://api.sbis.ru/retail/v2/nomenclature/list?"+q,headers={"X-SBISAccessToken":token}))
    print("DETAIL",list(rs.keys()))
    return rs.get("nomenclatures",rs.get("items",[]))
rows=search("молочай")
print("DETAIL",len(rows))
for item in rows:
    if "беложил" not in item.get("name","").lower(): continue
    hits=search(item["nomNumber"])
    print("CHECK",[(str(r.get("id")).isdigit(),r.get("isParent"),r.get("nomNumber")==item["nomNumber"],r.get("id")==item["id"],r.get("name")==item["name"]) for r in hits])
    call={"jsonrpc":"2.0","protocol":6,"id":1,"method":"Номенклатура.Прочитать","params":{"ИдО":int(item["id"]),"Расширение":None}}
    rs=request_json(urllib.request.Request("https://online.sbis.ru/service/?srv=1",data=json.dumps(call).encode(),headers={"X-SBISAccessToken":token,"Content-Type":"application/json-rpc;charset=utf-8"}))["result"]
    rec=dict(zip([i["n"] for i in rs["s"]],rs["d"]))
    print("CHECK",str(rec.get("@Номенклатура"))==str(item["id"]),rec.get("НомНомер")==item["nomNumber"],bool(rec.get("Идентификатор")),rec.get("Идентификатор")==item.get("externalId"))
