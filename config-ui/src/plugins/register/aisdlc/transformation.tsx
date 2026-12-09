/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 */

import { useEffect } from 'react';
import { CaretRightOutlined } from '@ant-design/icons';
import { Collapse, Input, Select, theme } from 'antd';

import { Block } from '@/components';

interface Props {
  entities: string[];
  transformation: any;
  setTransformation: React.Dispatch<React.SetStateAction<any>>;
  setHasError: React.Dispatch<React.SetStateAction<boolean>>;
}

const parsers = [
  { label: 'Usage summaries only', value: '' },
  { label: 'RFE assessment (rfe_assess)', value: 'rfe_assess' },
  { label: 'Strategy pipeline (strat_pipeline)', value: 'strat_pipeline' },
  { label: 'Epic Decomposer (epic_decomposer)', value: 'epic_decomposer' },
  { label: 'RFE Auto-Revision (rfe_autofixer)', value: 'rfe_autofixer' },
  { label: 'Test Plan (test_plan)', value: 'test_plan' },
];

export const AisdlcTransformation = ({ entities, transformation, setTransformation, setHasError }: Props) => {
  const { token } = theme.useToken();

  const usageMode = transformation.usageMode || 'off';

  useEffect(() => {
    const missing =
      !transformation.tenantId ||
      !transformation.sourceId ||
      !transformation.stationId ||
      (!transformation.parser && usageMode !== 'summary');
    setHasError(missing);
  }, [transformation, usageMode, setHasError]);

  const setField = (key: string, value: string) => {
    setTransformation({ ...transformation, [key]: value });
  };

  if (!entities.includes('CODE')) {
    return null;
  }

  return (
    <Collapse
      bordered={false}
      defaultActiveKey={['CODE']}
      expandIcon={({ isActive }) => <CaretRightOutlined rotate={isActive ? 90 : 0} rev="" />}
      style={{ background: token.colorBgContainer }}
      size="large"
      items={[
        {
          key: 'CODE',
          label: 'Station',
          style: {
            marginBottom: 24,
            background: token.colorFillAlter,
            borderRadius: token.borderRadiusLG,
            border: 'none',
          },
          children: (
            <>
              <Block title="Tenant" description="Tenant that owns these observations." required>
                <Input value={transformation.tenantId ?? ''} onChange={(e) => setField('tenantId', e.target.value)} />
              </Block>
              <Block
                title="Source"
                description="Stable source id for this repository. It is part of observation identity."
                required
              >
                <Input value={transformation.sourceId ?? ''} onChange={(e) => setField('sourceId', e.target.value)} />
              </Block>
              <Block title="Station" description="Station id, for example rfe-creator or strategy-creator." required>
                <Input value={transformation.stationId ?? ''} onChange={(e) => setField('stationId', e.target.value)} />
              </Block>
              <Block title="Display name" description="Optional label. Defaults to the station id when left empty.">
                <Input
                  value={transformation.displayName ?? ''}
                  onChange={(e) => setField('displayName', e.target.value)}
                />
              </Block>
              <Block
                title="Parser"
                description="Station results to collect, or usage summaries only."
                required={usageMode !== 'summary'}
                error={
                  !transformation.parser && usageMode !== 'summary'
                    ? 'Enable Usage telemetry → Usage summaries, or choose a parser.'
                    : undefined
                }
              >
                <Select
                  style={{ width: '100%' }}
                  placeholder="Select a parser"
                  value={transformation.parser ?? ''}
                  options={parsers}
                  onChange={(value) => setField('parser', value)}
                />
              </Block>
              <Block
                title="Usage telemetry"
                description="Collect agentic-telemetry/v1 usage.json summaries alongside station results. Raw logs stay in Git."
              >
                <Select
                  style={{ width: '100%' }}
                  value={usageMode}
                  options={[
                    { label: 'Disabled', value: 'off' },
                    { label: 'Usage summaries', value: 'summary' },
                  ]}
                  onChange={(value) => setField('usageMode', value)}
                />
              </Block>
              <Block title="Branch" description="Optional. Empty uses the repository default branch.">
                <Input value={transformation.branch ?? ''} onChange={(e) => setField('branch', e.target.value)} />
              </Block>
              <Block
                title="Path prefix"
                description="Optional directory or file prefix. With incremental collection, use only a stable parent directory (not a run folder)."
              >
                <Input
                  value={transformation.pathPrefix ?? ''}
                  onChange={(e) => setField('pathPrefix', e.target.value)}
                />
              </Block>
              <Block
                title="Collection mode"
                description="Incremental: start at the newest run, then collect new runs. Full tree: collect every run folder. If run folder names differ, choose a run style below. Changing the mode, branch, path prefix, or run style restarts from the newest matching run."
              >
                <Select
                  aria-label="Collection mode"
                  style={{ width: '100%' }}
                  value={transformation.collectionMode || 'full'}
                  options={[
                    { label: 'Full tree', value: 'full' },
                    { label: 'Incremental runs', value: 'incremental' },
                  ]}
                  onChange={(value) => setField('collectionMode', value)}
                />
              </Block>
              {(transformation.collectionMode || 'full') === 'incremental' && (
                <Block
                  title="Run style"
                  description="Auto rejects mixed folder styles. GitLab job IDs ignores timestamp folders under the same prefix. Timestamp ignores job folders; different timestamp formats still cannot be ordered together."
                >
                  <Select
                    aria-label="Run style"
                    style={{ width: '100%' }}
                    value={transformation.runStyle || ''}
                    options={[
                      { label: 'Auto (reject mixed styles)', value: '' },
                      { label: 'GitLab job IDs', value: 'job' },
                      { label: 'Timestamp folders', value: 'timestamp' },
                    ]}
                    onChange={(value) => setField('runStyle', value)}
                  />
                </Block>
              )}
            </>
          ),
        },
      ]}
    />
  );
};
