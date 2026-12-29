import React from 'react'
import {
  getSubErrorsAt,
  mapStateToControlWithDetailProps,
  Resolve,
} from '@jsonforms/core'
import {
  areEqual,
  ctxDispatchToArrayControlProps,
  withJsonFormsContext,
} from '@jsonforms/react'
import {
  materialArrayControlTester,
  materialArrayLayoutTester,
} from '@jsonforms/material-renderers'
import { MaterialArrayControlRenderer } from '@jsonforms/material-renderers/lib/complex/MaterialArrayControlRenderer'
import { MaterialArrayLayoutRenderer } from '@jsonforms/material-renderers/lib/layouts/MaterialArrayLayoutRenderer'
import {
  MaterialListWithDetailRenderer,
  materialListWithDetailTester,
} from '@jsonforms/material-renderers/lib/additional/MaterialListWithDetailRenderer'

// JSONForms 2.5 matches child errors with a bare prefix, so it also counts the
// array's own errors (and those of sibling fields sharing the prefix) as child errors.
const mapStateToArrayLayoutProps = (state, ownProps) => {
  const { errors, ...props } = mapStateToControlWithDetailProps(state, ownProps)
  const schema = Resolve.schema(props.schema, 'items', props.rootSchema)
  const childErrors = getSubErrorsAt(
    `${props.path}.`,
    schema,
  )(state).map((error) => error.message)
  return {
    ...props,
    schema,
    data: props.data?.length ?? 0,
    errors: [errors, ...childErrors].filter(Boolean).join('\n'),
    minItems: props.schema.minItems,
  }
}

const withArrayLayoutProps = (Component) => {
  const Memoized = React.memo(Component, areEqual)
  return withJsonFormsContext(({ ctx, props }) => (
    <Memoized
      {...mapStateToArrayLayoutProps({ jsonforms: { ...ctx } }, props)}
      {...ctxDispatchToArrayControlProps(ctx.dispatch)}
    />
  ))
}

export const ArrayControlRenderer = {
  tester: materialArrayControlTester,
  renderer: withArrayLayoutProps(MaterialArrayControlRenderer),
}

export const ArrayLayoutRenderer = {
  tester: materialArrayLayoutTester,
  renderer: withArrayLayoutProps(MaterialArrayLayoutRenderer),
}

export const ListWithDetailRenderer = {
  tester: materialListWithDetailTester,
  renderer: withArrayLayoutProps(MaterialListWithDetailRenderer),
}
