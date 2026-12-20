// Bundle with scripts/query-bundle.cjs. Only the resulting bundle ships in the Go binary.
import {evaluateXPath, evaluateXPathToStrings} from 'fontoxpath';
import {parseXmlDocument, XMLSerializer} from 'slimdom';

export function evaluate(xml, expression, mode, fragment) {
  const document = parseXmlDocument(xml);
  const options = {language: evaluateXPath.XQUERY_3_1_LANGUAGE};
  const xpath = path => evaluateXPathToStrings(path, document, null, {}, options)[0] || '';
  if (mode === 'script') {
    const dispatch = new Function('body', 'xpath', '"use strict";\n' + expression);
    return String(dispatch(xml, xpath));
  }
  if (mode === 'xpath') return xpath(expression);
  const items = evaluateXPath(expression, document, null, {}, evaluateXPath.ALL_RESULTS_TYPE, options);
  if (mode === 'fragment' || mode === 'replace') {
    if (items.length !== 1 || items[0]?.nodeType !== 1 || items[0].ownerDocument !== document)
      throw new Error('Select exactly one XML element in the message');
    const node = items[0], serializer = new XMLSerializer();
    if (mode === 'fragment') return serializer.serializeToString(node);
    const replacement = parseXmlDocument(fragment).documentElement;
    node.parentNode.replaceChild(document.importNode(replacement, true), node);
    return serializer.serializeToString(document);
  }
  return items.map(x => x && x.nodeType === 1 ? new XMLSerializer().serializeToString(x)
    : x && x.nodeType ? x.textContent : String(x)).join(' ');
}
