#!/usr/bin/python3.14
"""Provider checks invoked by the existing Vinculum program transport."""
import hashlib
import json
from pathlib import Path
import sys
root, workspace, evidence = map(lambda p: Path(p).resolve(), sys.argv[1:])
request = json.load(sys.stdin)
if request.get('protocol') != 'abakuc.provider/v1':
    raise ValueError('unsupported protocol')
node = request['node']
def sha(path):
    return 'sha256:' + hashlib.sha256(path.read_bytes()).hexdigest()
def emit(value):
    print(json.dumps({'output': value}))
if node == 'discovery':
    for repo, record in json.loads((root/'docs/discovery-inputs.json').read_text()).items():
        for relative, expected in record['files'].items():
            if sha(workspace/repo/relative) != expected:
                raise ValueError('discovery input changed: '+repo+'/'+relative)
    report = root/'docs/discovery.txt'
    emit({'discovery': {'report': report.read_text(), 'sha256': sha(report),
                       'inputs': sha(root/'docs/discovery-inputs.json')}})
elif node == 'syntax':
    if request['inputs']['discovery']['sha256'] != sha(root/'docs/discovery.txt'):
        raise ValueError('discovery packet changed')
    sys.path.insert(0, str(workspace/'docs/proofs/portable'))
    from prepare import verify_tools
    from gate import compile_case, guard_errors
    tools = verify_tools(workspace/'docs/.tools/linux-x64', 'linux-x64')
    results = []
    for record in json.loads((root/'proofs/manifest.candidate.json').read_text()):
        source, initial = root/record['source'], root/record['initial']
        if sha(source) != record['source_sha256'] or sha(initial) != record['initial_sha256']:
            raise ValueError('model pin mismatch')
        raw, valuation = source.read_bytes(), json.loads(initial.read_text())
        directory = evidence/record['name']
        ir = compile_case(tools, raw, valuation, directory)
        if guard_errors(ir, record):
            raise ValueError('positive finite guard/stutter control failed')
        controls=[]
        for index, mutation in enumerate(record['mutations']):
            removed = mutation['remove'].encode()
            if raw.count(removed) != 1:
                raise ValueError('mutation does not identify one guard')
            mutant = compile_case(tools, raw.replace(removed,b'',1), valuation,
                                  directory/('mutation-'+str(index)))
            if not guard_errors(mutant, record):
                raise ValueError('negative guard control was not detected')
            controls.append(index)
        if record['stutter']:
            mutant=compile_case(tools,raw.replace(b'ensures: remote.state = remote.state',
                                                b'ensures: remote.state = absent',1),
                                valuation,directory/'mutation-observation')
            if not guard_errors(mutant,record):
                raise ValueError('effectful preview was not detected')
            controls.append('effectful-preview')
        results.append({'name':record['name'],'rows':len(ir['transitions']),
                        'negative_controls':controls,'source':sha(source),
                        'scope':'parser + independent finite enumeration; NOT BendTT proof'})
    result={'models':results,'model_checked':'BLOCKED: qualified ARM64 kernel required',
            'implementation':'BLOCKED','acceptance':'BLOCKED'}
    (evidence/'syntax-result.json').write_text(json.dumps(result,indent=2)+'\n')
    emit({'syntax':result})
elif node == 'readiness':
    matrix=json.loads((root/'docs/api-matrix.json').read_text())
    if any(item['managed_ready'] is not True for item in matrix):
        raise ValueError('BLOCKED: public managed resource contracts absent; no Project lifecycle or deployment authority')
    raise ValueError('BLOCKED: independent contract and acceptance approval still required')
else:
    raise ValueError('unsupported session node')
