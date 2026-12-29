"""One-day read-only field audit. Print only predefined labels, never values or unknown keys."""
import datetime
import json
import os
import urllib.parse
import urllib.request

def fetch(url,headers,body=None):
    req=urllib.request.Request(url,headers=headers,data=body)
    with urllib.request.urlopen(req,timeout=40) as response:
        return json.load(response)

def fields(x):
    if isinstance(x,list):
        for row in x:
            yield from fields(row)
    if isinstance(x,dict):
        for key,value in x.items():
            yield key.lower(),value
            yield from fields(value)

def nonzero(value):
    try:
        return float(value or 0)>0
    except (ValueError,TypeError):
        return False

def summarize(rows):
    allowed="CertificateSum PayCertificate TotalCertificate CertificateNumber CertificateId CertificateUUID CertificateCode CertificateSerialNumber GiftCardNumber Certificate Certificates SaleCertificates PaymentCertificates SerialNumbers SerialNumber FullNumber CheckNumber FiscalNumber FiscalSign FiscalStorageNumber KKTNumber KKTFiscalNumber FN FD FNNumber FiscalDocumentNumber FiscalDriveNumber FiscalAccumulatorNumber".split()
    paid=[]
    issued=[]
    for row in rows:
        pairs=list(fields(row))
        if any(key in ('paycertificate','certificatesum','totalcertificate') and nonzero(value) for key,value in pairs):
            paid.append(row)
        if any(isinstance(v,str) and 'подарочный сертификат' in v.lower() for _,v in pairs):
            issued.append(row)
    serials=set()
    def collect_serials(v):
        if isinstance(v,list):
            for item in v: collect_serials(item)
        elif isinstance(v,dict):
            for k,item in v.items():
                if k.lower() in ('number','fullnumber','serialnumber','serialnumbers'):collect_serials(item)
        elif isinstance(v,str) and v.isdigit() and 1<=len(v)<=20:
            serials.add(v)
    for k,v in fields(issued):
        if k in ('serialnumber','serialnumbers','fullnumber'): collect_serials(v)
    def matches(v):
        if isinstance(v,list):return any(matches(x) for x in v)
        if isinstance(v,dict):return any(matches(x) for x in v.values())
        return isinstance(v,str) and v in serials
    print("Usable numeric serial included in issued positions:",bool(serials))
    print("Issued serial found as a complete field in redeemed sale:", matches(paid))
    print("Sales data available:",bool(rows))
    for label,subset in [('Issue',issued),('Redemption',paid)]:
        keys={k for k,v in fields(subset) if v not in (None, '',[],{})}
        print(label,"found:",bool(subset))
        for field in ("CheckNumber","FiscalNumber","KKTFiscalNumber","KKTNumber"):
            vals=[str(v) for k,v in fields(subset) if k==field.lower() and v]
            print(label,field,"format candidates",{"storage":any(v.isdigit() and len(v)==16 for v in vals),"document":any(v.isdigit() and len(v)<=10 for v in vals)})
        print(label,"additional receipt identifiers:",[field for field in ("DriveNumber","FP","DocumentNumber","StorageNumber","KKTSerialNumber","FNSerialNumber","FiscalMemoryNumber","FiscalDocument","FiscalDrive","CashboxNumber","DocumentFiscalNumber") if field.lower() in keys])
        print(label,"present:",[k for k in allowed if k.lower() in keys])
        print(label,"other certificate fields:",any(('certif' in k or 'gift' in k or 'сертификат' in k) and k not in {f.lower() for f in allowed} for k in keys))
        print(label,"other serial fields:",any('serial' in k and k not in {f.lower() for f in allowed} for k in keys))

def main():
    auth=fetch('https://online.sbis.ru/oauth/service/',{'Content-Type':'application/json'},json.dumps({
        'app_client_id':os.environ['SABY_APP_CLIENT_ID'],'app_secret':os.environ['SABY_APP_SECRET'],'secret_key':os.environ['SABY_SECRET_KEY']}).encode())
    day=datetime.datetime.now(datetime.timezone(datetime.timedelta(hours=3))).date().isoformat()
    query=urllib.parse.urlencode(dict(pointId=os.environ['SABY_POINT_ID'],fromDateTime=day+' 00:00:00',toDateTime=day+' 23:59:59',page=0,pageSize=100))
    result=fetch('https://api.sbis.ru/retail/order/list?'+query,{'X-SBISAccessToken':auth['token']})
    summarize(result.get('orders') or result.get('sales') or [])

if __name__=='__main__':
    try:
        main()
    except Exception:
        raise SystemExit('Sales read unavailable')
