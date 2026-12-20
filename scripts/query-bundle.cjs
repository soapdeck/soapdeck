// Maintenance only: npm install --prefix <temp> --ignore-scripts esbuild@0.27.4 fontoxpath@3.34.0 slimdom@4.3.5
// node scripts/query-bundle.cjs <temp>/node_modules
const fs = require('node:fs'), path = require('node:path');
const modules = path.resolve(process.argv[2]);
const licenses = ['fontoxpath','slimdom','xspattern','prsc'].map(name => {
  const dir = path.join(modules, name);
  const license = fs.readdirSync(dir).find(f => /^licen[cs]e(\.\w+)?$/i.test(f));
  return `${name} ${require(path.join(dir, 'package.json')).version}\n${fs.readFileSync(path.join(dir,license),'utf8')}`;
});
require(path.join(modules,'esbuild')).buildSync({entryPoints:['internal/query/engine.js'],
  nodePaths:[modules], bundle:true, globalName:'engine', minify:true, target:'es2019',
  banner:{js:'/*!\n'+licenses.join('\n')+'\n*/'},outfile:'internal/query/engine.bundle.js'});
