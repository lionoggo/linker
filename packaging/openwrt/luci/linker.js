'use strict';
'require view';
'require rpc';
'require form';

// LuCI's Services › Linker: asks the router (rpcd, luci.linker) for a
// one-time sign-in link and opens Linker's web page with it, on the host
// this LuCI page was opened with and the port from /etc/config/linker.
// The router also says where the page is served now (res.hosts, res.any).
// When that is not the address LuCI was opened on (the WAN, a VPN), or
// nowhere (no LAN found), this page says so, links to the addresses it is
// on, and offers "option web" (LAN only, every address, an address) to
// change it, rather than opening a dead address (#317).
// Linker serves plain HTTP, so the link is http:// even under HTTPS LuCI.

var callLoginLink = rpc.declare({
	object: 'luci.linker',
	method: 'login_link'
});

function bracket(host) {
	return host.indexOf(':') >= 0 ? '[' + host + ']' : host;
}

// servedHere: the page is served on the host LuCI was opened with: every
// address does (res.any), or it is one of res.hosts. A name is taken as
// served: it may well resolve to one of them.
function servedHere(res) {
	var bare = window.location.hostname.replace(/^\[|\]$/g, '').toLowerCase();
	var hosts = Array.isArray(res.hosts) ? res.hosts : [];
	var literal = /^[0-9.]+$/.test(bare) || bare.indexOf(':') >= 0;
	return !!res.any || !literal || hosts.indexOf(bare) >= 0;
}

function linkerURL(host, res) {
	return 'http://' + host + ':' + res.port + '/login#code=' + res.code;
}

// openLinker: a fresh link each time (a code works once), on host (LuCI's
// own when not given).
function openLinker(host) {
	return callLoginLink().then(function(res) {
		if (res && res.code)
			window.location.replace(linkerURL(host || window.location.hostname, res));
	});
}

// webForm: where the page is served ("option web" and "option web_port").
// Saving restarts Linker (its procd reload trigger).
function webForm() {
	var m = new form.Map('linker', _('Where Linker\'s web page is served'),
		_('LAN only is the safe choice. Every address includes the WAN: anyone on the network the WAN is on can reach the sign-in page, so use it only when that network is private. The page is plain HTTP behind its password.'));
	var s = m.section(form.NamedSection, 'main', 'linker');
	s.anonymous = true;
	var o = s.option(form.Value, 'web', _('Serve on'),
		_('Or an interface and port (eth1:9099) or an address and port (192.168.1.1:9099).'));
	o.value('lan', _('LAN only'));
	o.value('all', _('Every address (also the WAN)'));
	o.value('off', _('Off'));
	o.default = 'lan';
	o.rmempty = false;
	o.validate = function(id, v) {
		if (/^(lan|all|off|0)$/.test(v) || /^([A-Za-z0-9_.@-]+|[0-9.]+|\[[0-9A-Fa-f:.]+\]):[0-9]{1,5}$/.test(v))
			return true;
		return _('lan, all, off, interface:port or address:port');
	};
	o = s.option(form.Value, 'web_port', _('Port'));
	o.datatype = 'port';
	o.placeholder = '9099';
	o.depends('web', 'lan');
	o.depends('web', 'all');
	return m.render();
}

return view.extend({
	load: function() {
		return callLoginLink().catch(function(err) {
			return { error: 'rpc', message: String(err) };
		});
	},

	render: function(res) {
		var title = E('h2', {}, [ 'Linker' ]);
		var hosts = (res && Array.isArray(res.hosts)) ? res.hosts : [];
		var here = window.location.hostname.replace(/^\[|\]$/g, '');

		if (!res || !res.code) {
			var msg = (res && res.message) || _('Linker did not answer.');
			var parts = [ title, E('div', { 'class': 'alert-message warning' }, [ msg ]) ];
			if (res && res.error == 'web_off')
				return webForm().then(function(f) { return E('div', {}, parts.concat([ f ])); });
			parts.push(E('p', {}, [ _('Over SSH: /etc/init.d/linker start, or see logread -e linker.') ]));
			return E('div', {}, parts);
		}

		if (!hosts.length && !res.any) {
			// Served nowhere yet: no LAN found, or an interface not there.
			return webForm().then(function(f) {
				return E('div', {}, [
					title,
					E('div', { 'class': 'alert-message warning' }, [
						_('Linker\'s web page is not served anywhere yet.'), ' ',
						res.web_error || '',
					]),
					E('p', {}, [ _('Choose where to serve it below, then Save & Apply.') ]),
					f
				]);
			});
		}

		if (!servedHere(res)) {
			// LuCI was opened on an address the page is not on (the WAN, a
			// VPN): say so, and link to where it is.
			var links = hosts.map(function(h) {
				return E('button', { 'class': 'btn cbi-button cbi-button-action', 'click': function() { return openLinker(bracket(h)); } },
					[ _('Open on %s').format(h) ]);
			});
			return webForm().then(function(f) {
				return E('div', {}, [
					title,
					E('div', { 'class': 'alert-message warning' }, [
						_('Linker\'s web page is not served on %s, the address you opened LuCI with. It is served on %s.').format(here, hosts.join(', '))
					]),
					E('p', {}, [ _('From a device on that network, open it there:') ]),
					E('p', {}, links),
					E('p', {}, [ _('To open it from here, serve it on this address too: choose Every address, or enter %s:%s, then Save & Apply.').format(bracket(here), res.port) ]),
					f
				]);
			});
		}

		var url = linkerURL(bracket(here), res);
		// Replace this page in the history, so Back returns to LuCI's
		// previous page rather than here (which would open Linker again).
		window.setTimeout(function() { window.location.replace(url); }, 0);
		return E('div', {}, [
			title,
			E('p', {}, [ _('Opening Linker…') ]),
			E('p', {}, [
				E('button', { 'class': 'btn cbi-button cbi-button-action', 'click': function() { return openLinker(); } }, [ _('Open Linker') ])
			])
		]);
	},

	handleReset: null
});
