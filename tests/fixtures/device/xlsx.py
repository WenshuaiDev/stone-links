"""Independent OOXML fixture writer and reader for the TLS and browser suites."""
from pathlib import Path
from xml.etree import ElementTree as ET
from xml.sax.saxutils import escape
from zipfile import ZipFile, ZIP_DEFLATED
import sys

base = Path('/fixture')
old = ['设备编码','设备名称','设备类型','设备厂商','设备型号','出厂序列号','备注']
headers = ['设备编码','设备名称','设备类型路径','型号编码','设备厂商','厂商型号','出厂序列号','备注']
ns='http://schemas.openxmlformats.org/spreadsheetml/2006/main'
rel='http://schemas.openxmlformats.org/officeDocument/2006/relationships'
package='http://schemas.openxmlformats.org/package/2006/relationships'

def create(name, rows, head=headers, extra='', hidden='', bad=None, link=False):
    with ZipFile(base/(name+'.xlsx'),'w',ZIP_DEFLATED) as z:
        z.writestr('[Content_Types].xml',f'<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>')
        z.writestr('_rels/.rels',f'<Relationships xmlns="{package}"><Relationship Id="rId1" Type="{rel}/officeDocument" Target="xl/workbook.xml"/></Relationships>')
        z.writestr('xl/workbook.xml',f'<workbook xmlns="{ns}" xmlns:r="{rel}"><sheets><sheet name="设备" {hidden} sheetId="1" r:id="rId1"/></sheets></workbook>')
        z.writestr('xl/_rels/workbook.xml.rels',f'<Relationships xmlns="{package}"><Relationship Id="rId1" Type="{rel}/worksheet" Target="worksheets/sheet1.xml"/></Relationships>')
        xml=[]
        for i,row in enumerate([head]+rows,1):
            cells=''.join(f'<c r="{chr(65+j)}{i}" t="inlineStr"><is><t>{escape(value)}</t></is></c>' for j,value in enumerate(row))
            if bad and i==2:
                cells=bad
            xml.append(f'<row r="{i}">{cells}</row>')
        z.writestr('xl/worksheets/sheet1.xml',f'<worksheet xmlns="{ns}"><sheetData>{"".join(xml)}</sheetData></worksheet>')
        if extra:
            z.writestr(extra,b'x')
        if link:
            z.writestr('xl/worksheets/_rels/sheet1.xml.rels',f'<Relationships xmlns="{package}"><Relationship Id="rId1" Type="{rel}/hyperlink" TargetMode="External" Target="https://example.invalid/"/></Relationships>')

def read(file, index=1):
    with ZipFile(file) as z:
        doc=ET.fromstring(z.read(f'xl/worksheets/sheet{index}.xml'))
        assert not any(n.tag.rsplit('}',1)[-1] in ('f','hyperlink') for n in doc.iter())
        assert not any('externalLink' in name for name in z.namelist())
        rows=[]
        for row in doc.findall('.//{*}row'):
            cells=row.findall('{*}c')
            assert all(c.get('t')=='inlineStr' for c in cells)
            rows.append([''.join(c.itertext()) for c in cells])
        return rows

if sys.argv[1]=='create':
    data=[['CJ-001','1 号采集器','采集器'],['YB-001','1 号应变计','应变计','','厂商甲','','00001','=1+2'],['YB-002','2 号应变计','应变计'],['YB-003','备用应变计','应变计']]
    create('old-seven',data,old)
    create('mixed-model',[[f'SEGMENT-{i:02}',f'预检变更{i:02}','','THERMO-11'] for i in range(21)]+[['SEGMENT-22','本行不受影响','计']])
    create('bound',[[f'BOUND-{i:03}','权限放大样本','','BOUND-300'] for i in range(1,301)])
    create('ambiguous',[['AM-1','多版本','','','样本厂','隔离样本']])
    create('stale-model',[['STALE-M','已停型号','','BOUND-300'],['GOOD-D','直接归类','计']])
    create('references',[['REF-1','型号编码','','MDL-00000001','','','000012'],['REF-2','厂商组合','','','甲厂','VW-800'],['REF-3','父类型','传感器']])
    create('six',[['SIX-1','首台','','MDL-00000001'],['SIX-2','次台','','MDL-00000001'],['SIX-3','确认','','MDL-00000001','','','000012'],['SIX-4','跳过','','MDL-00000001','','','000012'],['SIX-X','重复甲','计'],['six-x','重复乙','计']])
    create('six-fixed',[['SIX-5','重复甲','计'],['SIX-6','重复乙','计']])
    create('conflicts',[['','型号不符','','MDL-00000001','错厂商'],['','路径不符','采集设备','MDL-00000001'],['','缺厂商','','','','VW-800'],['','不存在','','MDL-99999999']])
    create('four',data[:1]+[[]]+data[1:])
    create('acquisition', [['CJ-006','补登仪器','采集设备/数据采集仪']])
    create('last',[[f'LAST-{i:02}',f'末页验证{i:02}','计'] for i in range(1,42)])
    create('paging',[[f'PG-{i:02}',f'UI-PAGE-{i:02}','计'] for i in range(1,22)])
    create('sample',[['UI-01','导入样本','应变计'],['UI-02','错误行甲','应变计'],['ui-02','错误行乙','应变计']])
    create('mixed',[['OK-01','合格','计'],['OK-02','疑似','计','','厂商甲','','00001'],['DUP','错误甲','计'],['dup','错误乙','计']])
    create('fixed',[['OK-03','错误甲','计'],['OK-04','错误乙','计']])
    for label in ['idle','busy']:
        create(label+'-import',[[f'{label}-{i}',f'{label}V10-import-{i}','导入测试'] for i in range(1000)])
    for n in (1,2,3):
        create('pairs'+str(n),[['','疑似 1','计','','同厂商'+str(n),'','001'],['','疑似 2','计','','同厂商'+str(n),'','001']])
    create('encrypted',data)
    archive=base/'encrypted.xlsx'
    # Mark the first member encrypted in both ZIP headers.
    payload=bytearray(archive.read_bytes())
    for magic,offset in [(b'PK\x03\x04',6),(b'PK\x01\x02',8)]:
        payload[payload.index(magic)+offset]|=1
    archive.write_bytes(payload)
    create('merged',data,bad='<mergeCell ref="A2:B2"/>')
    create('bad-column',data,head=headers+['额外列'])
    create('extra-sheet',data,extra='xl/worksheets/sheet2.xml')
    create('empty',[])
    create('wrong',data,headers[::-1])
    create('large',data*251)
    create('external',data,link=True)
    create('macro',data,extra='xl/vbaProject.bin')
    create('hidden',data,hidden='state="hidden"')
    create('illegal',[[],['TXT-01','正常行','计'],['TXT-02','x'*101,'计']],bad='<c r="A2"><f>1+2</f><v>3</v></c>')
    create('number',[[],['TXT-03','正常行','计']],bad='<c r="A2" t="n"><v>1</v></c>')
elif sys.argv[1]=='browser':
    rows=read(Path('/evidence/walkthrough.xlsx'))
    assert len(rows)==4 and sorted(r[0] for r in rows[1:])==['SPEC-D2','SPEC-D3','SPEC-D5']
    assert all(len(r)==14 and r[3:8]==['MDL-00000001','振弦应变计','甲厂','VW-800','V1.0'] for r in rows[1:])
    print('V05 browser workbook contained SPEC-D2, SPEC-D3, SPEC-D5 only')
elif sys.argv[1]=='read':
    out=Path('/evidence')
    assert read(out/'template.xlsx')==[headers]
    instructions=read(out/'template.xlsx',2)
    assert instructions[3]==headers and len(instructions)==7
    assert [row[6] for row in instructions[4:]]==['000012','000013','000014']
    assert instructions[4][3]=='MDL-00000001' and instructions[5][4:6]==['示例厂商','A1'] and instructions[6][2]=='传感器/应变传感器'
    failed=read(out/'failures.xlsx')
    assert failed[0]==headers and [r[0] for r in failed[1:]]==['DUP','dup']
    assert [r[1] for r in read(out/'failures.xlsx',2)[1:]]==['4','5']
    for filename in ['selection.xlsx','filter.xlsx']:
        rows=read(out/filename)
        assert len(rows)==3 and all(len(r)==14 for r in rows)
        assert '北京时间' in rows[0][-1] and '北京时间' in rows[0][-2]
        records={r[0]:r for r in rows[1:]}
        assert set(records)=={'YB-001','YB-002'}
        assert records['YB-001'][8]=='00001' and records['YB-001'][11]=='=1+2'
        assert records['YB-002'][10]=='实验室'
    for name in ['seven','seven-filter']:
        rows=read(out/(name+'.xlsx'))
        assert {r[0] for r in rows[1:]}=={'SPEC-D2','SPEC-D3','SPEC-D5'} and len(rows)==4
        assert all(len(r)==14 and r[3:8]==['MDL-00000001','振弦应变计','甲厂','VW-800','V1.0'] for r in rows[1:])
    assert [r[0] for r in read(out/'six-failures.xlsx')[1:]]==['SIX-X','six-x']
    assert [r[:2] for r in read(out/'six-failures.xlsx',2)[1:]]==[['2','6'],['3','7']]
    visible=read(out/'visible-twenty.xlsx')[1:]
    assert len(visible)==len({row[0] for row in visible})==20 and all(r[3]=='BOUND-300' for r in visible)
    print('B06 B11 E01 E02 E07 inspected workbook cells, source rows and text types')
elif sys.argv[1]=='scale':
    rows=read(Path('/evidence/limit.xlsx'))
    assert len(rows)==10001 and all(len(r)==14 for r in rows)
    assert [r[0] for r in rows[1:]]==[f'SCALE-{i:06}' for i in range(10000,0,-1)]
    assert [r[1] for r in rows[1:]]==[f'idleV10-export{i}' for i in range(10000,0,-1)]
    print('E02 E08 10000 unique rows in exact order; every cell is text')
